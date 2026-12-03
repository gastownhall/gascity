package scripts_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/build"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestWindowsCompileJobPreservesRequiredPlatformContract(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	job, ok := wf.Jobs["windows-lane"]
	if !ok {
		t.Fatal("required Windows cross-compile job is missing")
	}
	if job.Name != "Windows lane / cross-compile" || job.If != "" || job.ContinueOnError {
		t.Error("cross-compile identity, unconditional eligibility or failure propagation changed")
	}
	if job.RunsOn != "${{ needs.runner-policy.outputs.runner_16vcpu }}" {
		t.Error("Windows cross-compile bypasses the existing runner policy")
	}
	checkedOut := false
	for _, step := range job.Steps {
		if step.Run != "" && !checkedOut {
			t.Errorf("compile step %q runs before an eligible checkout", step.Name)
		}
		if step.Run != "" && (step.If != "" || step.ContinueOnError) {
			t.Errorf("compile step %q can skip or suppress failure", step.Name)
		}
		for _, retired := range []string{".github/windows-lane/build.txt", ".github/windows-lane/test-build.txt"} {
			if strings.Contains(step.Run, retired) {
				t.Errorf("compile step %q still consumes retired package selector %s", step.Name, retired)
			}
		}
		if strings.HasPrefix(step.Uses, "actions/checkout@") {
			if step.If != "" || step.ContinueOnError {
				t.Error("tested checkout can be skipped or its failure suppressed")
			} else {
				checkedOut = true
			}
			if ref := step.With["ref"]; ref != "" && ref != "${{ github.sha }}" {
				t.Errorf("checkout ref %q does not preserve the tested merge-group SHA", ref)
			}
		}
	}
	if !checkedOut {
		t.Error("cross-compile lost its eligible checkout")
	}
	var triggers map[string]struct {
		Types       []string `yaml:"types"`
		Paths       []string `yaml:"paths"`
		PathsIgnore []string `yaml:"paths-ignore"`
		Branches    []string `yaml:"branches"`
	}
	if err := wf.On.Decode(&triggers); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"pull_request", "merge_group", "push"} {
		trigger, ok := triggers[event]
		if !ok || len(trigger.Paths) != 0 || len(trigger.PathsIgnore) != 0 {
			t.Errorf("%s must retain unfiltered compile coverage", event)
		}
	}
	for _, event := range []string{"opened", "reopened", "synchronize", "ready_for_review"} {
		if !slices.Contains(triggers["pull_request"].Types, event) {
			t.Errorf("PR event %s lost required compile coverage", event)
		}
	}
	if !slices.Contains(triggers["merge_group"].Types, "checks_requested") || !slices.Contains(triggers["push"].Branches, "main") {
		t.Error("merge-queue or main-push coverage was lost")
	}
	native := wf.Jobs["windows-lane-test"]
	if native.Name != "Windows lane / native tests" || native.RunsOn != "${{ needs.runner-policy.outputs.runner_windows }}" || native.If != "" || native.ContinueOnError {
		t.Error("independent native Windows lane or its runner policy changed")
	}
	var nativeSelector bool
	for _, step := range native.Steps {
		if strings.Contains(step.Run, "Get-Content .github/windows-lane/test.txt") {
			nativeSelector = true
			if step.If != "" || step.ContinueOnError || step.Shell != "pwsh" {
				t.Error("native Windows step must be unconditional, unsuppressed and run under pwsh")
			}
			if err := checkNativeWindowsTestStep(step.Run); err != nil {
				t.Errorf("native Windows step must execute its selected tests and propagate failure: %v", err)
			}
			goFlags := wf.Env["GOFLAGS"]
			if value, ok := native.Env["GOFLAGS"]; ok {
				goFlags = value
			}
			if value, ok := step.Env["GOFLAGS"]; ok {
				goFlags = value
			}
			if strings.TrimSpace(goFlags) != "" {
				t.Error("native Windows GOFLAGS must preserve the unfiltered execution baseline")
			}
		}
	}
	if !nativeSelector {
		t.Error("native execution lost its independent package selector")
	}
	current := readWindowsPatternSet(t, filepath.Join(repoRoot(t), ".github/windows-lane/test.txt"))
	baseline := readWindowsPatternSet(t, filepath.Join(repoRoot(t), "scripts/testdata/windows-compile/native-execution.base.txt"))
	for pattern := range baseline {
		if !current[pattern] {
			t.Errorf("native Windows execution dropped previously covered pattern %s", pattern)
		}
	}
}

var (
	nativeGoTestLine = regexp.MustCompile(`^go\s+test((?:\s+-v|\s+-count=1)*)\s+@\(\s*Get-Content\s+\.github/windows-lane/test\.txt\s*\)(?:\s+2>&1\s*\|\s*Tee-Object\s+-FilePath\s+\S+\s+-Append)?$`)
	nativeExitCheck  = regexp.MustCompile(`^if\s*\(\s*\$LASTEXITCODE\s+-ne\s+0\s*\)\s*\{\s*exit\s+\$LASTEXITCODE\s*\}$`)
)

// checkNativeWindowsTestStep pins the native step's intent rather than its
// exact text. Selection: one go test over the whole test.txt list with
// -count=1 and no -run/-skip/-short/-list narrowing. Propagation: that line is
// the step's last non-empty line (pwsh then exits with its $LASTEXITCODE) or is
// followed directly by an explicit exit check. Leading header lines and the
// -v / Tee-Object log capture are allowed.
func checkNativeWindowsTestStep(script string) error {
	var lines []string
	for _, line := range strings.Split(script, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	found := -1
	for i, line := range lines {
		if !strings.Contains(line, "Get-Content .github/windows-lane/test.txt") {
			continue
		}
		if found >= 0 {
			return errors.New("more than one invocation reads the native test list")
		}
		found = i
	}
	if found < 0 {
		return errors.New("no invocation reads the native test list")
	}
	match := nativeGoTestLine.FindStringSubmatch(lines[found])
	if match == nil {
		return fmt.Errorf("selection line %q is not an unfiltered go test over the list", lines[found])
	}
	if !slices.Contains(strings.Fields(match[1]), "-count=1") {
		return fmt.Errorf("selection line %q lacks -count=1", lines[found])
	}
	if found == len(lines)-1 {
		return nil
	}
	if !nativeExitCheck.MatchString(lines[found+1]) {
		return fmt.Errorf("line after go test is %q: neither last in the step nor an exit-code check", lines[found+1])
	}
	return nil
}

// This runs the exact checked-in job shell, with a recording Go CLI double at
// the external compiler boundary. The double reports controlled failures only
// for a selected fixture package and phase. It proves selection and shell exit
// propagation; real compiler/linker/Actions/merge-block evidence stays separate.
func TestWindowsCompileJobDiscoversAllPackagesAndPropagatesFailures(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	job, ok := wf.Jobs["windows-lane"]
	if !ok {
		t.Fatal("Windows compile job is missing")
	}
	rootPackages := windowsModulePackages(t, repoRoot(t), "windows")
	darwinPackages := windowsModulePackages(t, repoRoot(t), "darwin")
	toolPackages := windowsModulePackages(t, filepath.Join(repoRoot(t), "tools/nogo"), "windows")
	toolPackages = slices.DeleteFunc(toolPackages, func(pkg string) bool { return pkg != "./analyzers" && !strings.HasPrefix(pkg, "./analyzers/") })
	if len(rootPackages) == 0 || len(toolPackages) == 0 {
		t.Fatal("source snapshot did not supply root and analyzer package sets")
	}
	for _, pkg := range []string{".", "./cmd/gc", "./internal/runtime/proctable"} {
		if !slices.Contains(rootPackages, pkg) {
			t.Fatalf("source snapshot omitted required Windows package %s", pkg)
		}
	}
	for _, tc := range []struct {
		name, phase string
		control     bool
		shells      []string
		wantPass    bool
	}{
		{"clean", "clean", false, nil, true},
		{"build", "build", false, nil, false},
		{"test", "test", false, nil, false},
		{"double_build_failure_control", "build", true, nil, false},
		{"double_test_failure_control", "test", true, nil, false},
		{"default_shell_pipeline_control", "build", true, []string{"", "", ""}, true},
		{"workflow_bash_pipeline_control", "build", true, []string{"bash", "", ""}, false},
		{"job_sh_overrides_workflow_bash_control", "build", true, []string{"bash", "sh", ""}, true},
		{"step_bash_overrides_job_sh_control", "build", true, []string{"sh", "sh", "bash"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windowsPkgs, macPkgs, analyzers := rootPackages, darwinPackages, toolPackages
			if tc.control {
				// The double/shell controls need only their synthetic package;
				// actual job cases always retain the full platform inventories.
				windowsPkgs, macPkgs, analyzers = nil, nil, nil
			}
			fixture := newWindowsCompileFixture(t, windowsPkgs, macPkgs, analyzers, tc.phase)
			runWF, runJob := wf, job
			steps := job.Steps
			if tc.control {
				// Check that the recording double rejects the selected failure
				// package before interpreting the actual job's negative result.
				flags := ""
				if tc.phase == "test" {
					flags = " -vet=off -run '^$' -exec /bin/true"
				}
				steps = []ciCriticalPathStep{{Run: "GOOS=windows go " + tc.phase + flags + " " + shellquote.Quote(fixture.newPackage)}}
				if tc.shells != nil {
					runWF.Defaults.Run.Shell, runJob.Defaults.Run.Shell, steps[0].Shell = tc.shells[0], tc.shells[1], tc.shells[2]
					steps[0].Run += " | cat"
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
			defer cancel()
			var out []byte
			var runErr error
			for index, step := range steps {
				if step.Run == "" {
					continue
				}
				run := windowsFixtureStep(t, fixture.root, fixture.env, runWF, runJob, step, index, nil)
				cmd := exec.CommandContext(ctx, run.program, run.args...)
				cmd.Dir, cmd.Env = run.dir, run.env
				cmd.WaitDelay = testutil.ExecRaceTimeout
				data, err := cmd.CombinedOutput()
				out = append(out, data...)
				if err != nil {
					runErr = err
					break // Actions' later default steps do not run after failure.
				}
			}
			if ctx.Err() != nil {
				t.Fatalf("compile-policy fixture exceeded its deadline: %v", ctx.Err())
			}
			if tc.control {
				if (runErr == nil) != tc.wantPass || !strings.Contains(string(out), "controlled Windows compile fixture:") {
					t.Fatalf("Go/shell fixture control pass=%v, want %v: %v\n%s", runErr == nil, tc.wantPass, runErr, out)
				}
				return
			}
			if tc.phase == "clean" {
				if runErr != nil {
					t.Fatalf("healthy compiler fixture failed: %v\n%s", runErr, out)
				}
				calls := readWindowsGoCalls(t, fixture.log)
				for _, target := range []struct{ scope, goos, command string }{
					{".", "windows", "build"},
					{".", "windows", "test"},
					{".", "darwin", "build"},
					{".", "darwin", "test"},
					{"tools/nogo", "windows", "build"},
					{"tools/nogo", "windows", "test"},
				} {
					selected := map[string]bool{}
					for _, call := range calls {
						if call.Scope == target.scope && call.GOOS == target.goos && call.Command == target.command {
							for _, pkg := range call.Selected {
								selected[pkg] = true
							}
							for _, arg := range call.Arguments {
								arg = normalizeWindowsGoFlag(arg)
								if strings.HasPrefix(arg, "-tags") || strings.HasPrefix(arg, "-overlay") || strings.HasPrefix(arg, "-modfile") || strings.HasPrefix(arg, "-toolexec") {
									t.Errorf("%s compile changes default source selection with %s", target.goos, arg)
								}
							}
							if windowsGoBoolFlag(t, call.Arguments, "n") {
								t.Errorf("%s %s is a dry run rather than compilation", target.goos, target.command)
							}
							if call.Command == "test" {
								compileOnly := windowsGoBoolFlag(t, call.Arguments, "c")
								wrapper := windowsGoFlagValue(call.Arguments, "exec")
								compileOnly = compileOnly || slices.Contains([]string{"/bin/true", "/usr/bin/true", "true"}, wrapper)
								if !compileOnly || windowsGoFlagValue(call.Arguments, "vet") != "off" {
									t.Errorf("%s test in %s must compile/link without running tests or duplicate vet: %v", target.goos, target.scope, call.Arguments)
								}
							}
						}
					}
					for _, pkg := range fixture.packages[target.scope][target.goos] {
						if !selected[pkg] {
							t.Errorf("%s %s in %s omitted package %s; compilation must follow the complete module package set", target.goos, target.command, target.scope, pkg)
						}
					}
				}
			} else {
				if runErr == nil {
					t.Errorf("Windows %s failure in newly added %s was missed or suppressed", tc.phase, fixture.newPackage)
				} else if !strings.Contains(string(out), "controlled Windows compile fixture:") {
					t.Fatalf("fixture failed before the intended compile boundary: %v\n%s", runErr, out)
				}
			}
		})
	}
}

type windowsGateNeed struct {
	Result *string `json:"result,omitempty"`
}

func TestWindowsCompileFlagsMatchGoFlagParsing(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"defaults", nil},
		{"bare_booleans", []string{"-n", "--c"}},
		{"numeric_booleans", []string{"--n=1", "-c=0"}},
		{"uppercase_booleans", []string{"-n=TRUE", "--c=FALSE"}},
		{"last_value_wins", []string{"-n=true", "--n=false", "--c=1", "-c=0"}},
		{"execution_flags", []string{"--exec", "/bin/true", "--vet=off", "--toolexec=/bin/true"}},
		{"source_flags", []string{"--tags=ci", "--overlay=fixture.json", "--modfile=fixture.mod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// cmd/go uses flag's boolean parsing, including alternate spellings.
			// Compare the observer with that implementation rather than a second
			// hand-written expectation for Go's flag grammar.
			parser := flag.NewFlagSet("compile-fixture", flag.ContinueOnError)
			parser.SetOutput(io.Discard)
			var wantDryRun, wantCompileOnly bool
			parser.BoolVar(&wantDryRun, "n", false, "")
			parser.BoolVar(&wantCompileOnly, "c", false, "")
			stringsByFlag := map[string]*string{}
			for _, name := range []string{"exec", "vet", "toolexec", "tags", "overlay", "modfile"} {
				value := new(string)
				stringsByFlag[name] = value
				parser.StringVar(value, name, "", "")
			}
			if err := parser.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if windowsGoBoolFlag(t, tc.args, "n") != wantDryRun || windowsGoBoolFlag(t, tc.args, "c") != wantCompileOnly {
				t.Error("recorded boolean flags disagree with Go's flag parser")
			}
			for name, want := range stringsByFlag {
				if got := windowsGoFlagValue(tc.args, name); got != *want {
					t.Errorf("flag %s = %q, Go parser gives %q", name, got, *want)
				}
			}
		})
	}
}

func TestWindowsRequiredAggregatesRejectNonSuccess(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	for _, jobName := range []string{"check", "ci-required"} {
		job, ok := wf.Jobs[jobName]
		if !ok || !slices.Contains(job.Needs, "windows-lane") || job.ContinueOnError {
			t.Fatalf("%s does not fan in the Windows compile result", jobName)
		}
		var summary ciCriticalPathStep
		runSteps := 0
		for _, step := range job.Steps {
			if step.Run != "" {
				summary = step
				runSteps++
			}
		}
		if runSteps != 1 || summary.If != "" || summary.ContinueOnError {
			t.Fatalf("%s must execute one unconditional summary and propagate its failure", jobName)
		}
		binding := job.Env["NEEDS_JSON"]
		if value, ok := summary.Env["NEEDS_JSON"]; ok {
			binding = value
		}
		if binding != "${{ toJSON(needs) }}" || summary.Run == "" {
			t.Fatalf("%s does not bind the actual needs snapshot to its summary", jobName)
		}
		for _, tc := range []struct {
			name, value                         string
			resultPresent, jobPresent, wantPass bool
			optionalSkips                       bool
		}{
			{"success", "success", true, true, true, false},
			{"optional_path_skips", "success", true, true, true, true},
			{"failure", "failure", true, true, false, false},
			{"canceled", "cancelled", true, true, false, false}, //nolint:misspell // GitHub Actions result value.
			{"skipped", "skipped", true, true, false, false},
			{"unknown", "unknown", true, true, false, false},
			{"empty_result", "", true, true, false, false},
			{"missing_result", "", false, true, false, false},
			{"missing_windows_job", "", false, false, false, false},
		} {
			t.Run(jobName+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				success, skipped := "success", "skipped"
				needs := map[string]windowsGateNeed{}
				for _, name := range job.Needs {
					needs[name] = windowsGateNeed{Result: &success}
				}
				delete(needs, "windows-lane")
				if tc.jobPresent {
					var result *string
					if tc.resultPresent {
						result = &tc.value
					}
					needs["windows-lane"] = windowsGateNeed{Result: result}
				}
				if tc.optionalSkips {
					needs["credential-provider-windows"], needs["pack-gate"] = windowsGateNeed{Result: &skipped}, windowsGateNeed{Result: &skipped}
				}
				data, err := json.Marshal(needs)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
				defer cancel()
				env := []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GITHUB_WORKSPACE=" + root, "GITHUB_STEP_SUMMARY=" + filepath.Join(root, "summary.md"), "PYTHONNOUSERSITE=1"}
				run := windowsFixtureStep(t, root, env, wf, job, summary, 0, map[string]string{"NEEDS_JSON": string(data)})
				cmd := exec.CommandContext(ctx, run.program, run.args...)
				cmd.Dir, cmd.Env = run.dir, run.env
				cmd.WaitDelay = testutil.ExecRaceTimeout
				out, runErr := cmd.CombinedOutput()
				if ctx.Err() != nil {
					t.Fatal(ctx.Err())
				}
				if (runErr == nil) != tc.wantPass {
					t.Errorf("actual %s aggregate pass=%v for Windows %s, want %v; output: %s", jobName, runErr == nil, tc.name, tc.wantPass, out)
				}
			})
		}
	}
}

type windowsCompileFixture struct {
	root, log, newPackage string
	env                   []string
	packages              map[string]map[string][]string
}

type windowsGoCall struct {
	Scope     string   `json:"scope"`
	GOOS      string   `json:"goos"`
	Command   string   `json:"command"`
	Arguments []string `json:"arguments"`
	Selected  []string `json:"selected"`
}

func newWindowsCompileFixture(t *testing.T, rootPackages, darwinPackages, toolPackages []string, phase string) windowsCompileFixture {
	t.Helper()
	root := t.TempDir()
	digest := sha256.Sum256([]byte(root))
	newPackage := "./new_package_" + hex.EncodeToString(digest[:8])
	if slices.Contains(rootPackages, newPackage) {
		t.Fatal("fixture package unexpectedly already exists in the source inventory")
	}
	darwinOnly := "./darwin_only_" + hex.EncodeToString(digest[:8])
	packages := map[string]map[string][]string{
		".": {
			"windows": append(slices.Clone(rootPackages), newPackage),
			"darwin":  append(slices.Clone(darwinPackages), newPackage, darwinOnly),
		},
		"tools/nogo": {"windows": slices.Clone(toolPackages)},
	}
	for scope, platforms := range packages {
		if err := os.MkdirAll(filepath.Join(root, scope), 0o700); err != nil {
			t.Fatal(err)
		}
		for goos, list := range platforms {
			slices.Sort(list)
			for _, pkg := range list {
				dir := filepath.Join(root, scope, filepath.FromSlash(pkg))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "fixture_"+goos+".go"), []byte("package fixture\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(root, scope, "go.mod"), []byte("module example.invalid/windows-gate-fixture\n\ngo 1.26\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	failureFile := filepath.Join(newPackage, "regression_windows.go")
	if phase == "test" {
		failureFile = filepath.Join(newPackage, "regression_windows_test.go")
	}
	if phase != "clean" {
		if err := os.WriteFile(filepath.Join(root, failureFile), []byte("//go:build windows\n\npackage fixture\nvar _ = WindowsGateFixtureMissing\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"build.txt", "test-build.txt"} {
		original := filepath.Join(repoRoot(t), ".github/windows-lane", name)
		data, err := os.ReadFile(original)
		if errors.Is(err, os.ErrNotExist) {
			continue // corrected job has retired these selectors.
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, ".github/windows-lane", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	python := windowsFixtureTool(t, "python3")
	double, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts/testdata/windows-compile/go_fixture.py"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "go"), append([]byte("#!"+python+"\n"), double...), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "go-calls.jsonl")
	config := struct {
		Root         string                         `json:"root"`
		Packages     map[string]map[string][]string `json:"packages"`
		Module       string                         `json:"module"`
		Log          string                         `json:"log"`
		NewPackage   string                         `json:"new_package"`
		FailurePhase string                         `json:"failure_phase"`
		FailureFile  string                         `json:"failure_file"`
	}{root, packages, "example.invalid/windows-gate-fixture", log, newPackage, phase, failureFile}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "go-fixture.json")
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + filepath.Dir(python) + ":/usr/bin:/bin", "HOME=" + root, "GITHUB_WORKSPACE=" + root, "WINDOWS_GATE_FIXTURE=" + configPath, "PYTHONNOUSERSITE=1"}
	return windowsCompileFixture{root: root, log: log, newPackage: newPackage, env: env, packages: packages}
}

type windowsFixtureInvocation struct {
	program, dir string
	args, env    []string
}

func windowsFixtureStep(t *testing.T, root string, baseEnv []string, wf ciCriticalPathWorkflow, job ciCriticalPathJob, step ciCriticalPathStep, index int, bindings map[string]string) windowsFixtureInvocation {
	t.Helper()
	jobEnv := maps.Clone(wf.Env)
	if jobEnv == nil {
		jobEnv = map[string]string{}
	}
	maps.Copy(jobEnv, job.Env)
	maps.Copy(jobEnv, step.Env)
	maps.Copy(jobEnv, bindings)
	env := slices.Clone(baseEnv)
	for key, value := range jobEnv {
		if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(key) || strings.Contains(value, "${{") {
			t.Fatalf("bind fixture env %q explicitly before execution", key)
		}
		if slices.Contains([]string{"PATH", "HOME", "GITHUB_WORKSPACE", "GITHUB_STEP_SUMMARY", "WINDOWS_GATE_FIXTURE", "PYTHONNOUSERSITE", "PYTHONPATH", "PYTHONHOME", "BASH_ENV", "ENV", "SHELLOPTS", "BASHOPTS"}, key) {
			t.Fatalf("env %q conflicts with owned fixture controls", key)
		}
		env = append(env, key+"="+value)
	}
	dir, shell := wf.Defaults.Run.WorkingDirectory, wf.Defaults.Run.Shell
	if job.Defaults.Run.WorkingDirectory != "" {
		dir = job.Defaults.Run.WorkingDirectory
	}
	if job.Defaults.Run.Shell != "" {
		shell = job.Defaults.Run.Shell
	}
	if step.WorkingDirectory != "" {
		dir = step.WorkingDirectory
	}
	if step.Shell != "" {
		shell = step.Shell
	}
	clean := filepath.Clean(dir)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		t.Fatalf("step directory %q escapes the owned fixture", dir)
	}
	// Match Actions' Linux shell defaults and execute each temporary script
	// separately. Unspecified bash uses -e; explicit bash also uses pipefail.
	// https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstepsshell
	program, args := "bash", []string{"-e"}
	switch shell {
	case "":
	case "bash":
		args = []string{"--noprofile", "--norc", "-e", "-o", "pipefail"}
	case "sh":
		program = "sh"
	default:
		t.Fatalf("model explicit shell %q before executing the CI fixture", shell)
	}
	copyWindowsRunnerReferences(t, root, step.Run)
	path := filepath.Join(root, fmt.Sprintf("ci-step-%d.sh", index))
	if err := os.WriteFile(path, []byte(step.Run), 0o600); err != nil {
		t.Fatal(err)
	}
	return windowsFixtureInvocation{program: windowsFixtureTool(t, program), args: append(args, path), dir: filepath.Join(root, clean), env: env}
}

func copyWindowsRunnerReferences(t *testing.T, root, source string) {
	t.Helper()
	for _, path := range regexp.MustCompile(`(?:\.github/)?scripts/[A-Za-z0-9_./-]+`).FindAllString(source, -1) {
		clean := filepath.Clean(path)
		if strings.HasPrefix(clean, "..") {
			t.Fatal("runner reference escaped repository fixture")
		}
		data, err := os.ReadFile(filepath.Join(repoRoot(t), clean))
		if err != nil {
			t.Fatalf("read checked-in runner %s: %v", clean, err)
		}
		copyPath := filepath.Join(root, clean)
		if err := os.MkdirAll(filepath.Dir(copyPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copyPath, data, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func windowsModulePackages(t *testing.T, root, goos string) []string {
	t.Helper()
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = goos, "amd64", false
	var result []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		if path != root {
			name := entry.Name()
			if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, "bazel-") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // ./... does not cross nested modules.
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		pkg, err := ctx.ImportDir(path, 0)
		if err != nil {
			var noGo *build.NoGoError
			if !errors.As(err, &noGo) {
				return fmt.Errorf("inventory Windows package %s: %w", path, err)
			}
		}
		if pkg == nil || len(pkg.GoFiles)+len(pkg.CgoFiles)+len(pkg.TestGoFiles)+len(pkg.XTestGoFiles) == 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := "."
		if rel != "." {
			name = "./" + filepath.ToSlash(rel)
		}
		result = append(result, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(result)
	return result
}

func readWindowsGoCalls(t *testing.T, path string) []windowsGoCall {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	})
	var calls []windowsGoCall
	decoder := json.NewDecoder(file)
	for {
		var call windowsGoCall
		if err := decoder.Decode(&call); errors.Is(err, io.EOF) {
			return calls
		} else if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
}

func windowsGoFlagValue(args []string, flag string) string {
	result := ""
	if flag == "c" || flag == "n" {
		result = "false"
	}
	for index, arg := range args {
		arg = normalizeWindowsGoFlag(arg)
		if value, ok := strings.CutPrefix(arg, "-"+flag+"="); ok {
			result = value
		}
		if arg == "-"+flag {
			if flag == "c" || flag == "n" {
				result = "true"
			} else if index+1 < len(args) {
				result = args[index+1]
			}
		}
	}
	return result
}

func normalizeWindowsGoFlag(arg string) string {
	if strings.HasPrefix(arg, "--") {
		return arg[1:]
	}
	return arg
}

func windowsGoBoolFlag(t *testing.T, args []string, name string) bool {
	t.Helper()
	value, err := strconv.ParseBool(windowsGoFlagValue(args, name))
	if err != nil {
		t.Fatalf("invalid recorded Go boolean flag %s: %v", name, err)
	}
	return value
}

func readWindowsPatternSet(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if value := strings.TrimSpace(line); value != "" {
			result[value] = true
		}
	}
	return result
}

func windowsFixtureTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("required CI fixture tool %s: %v", name, err)
	}
	return path
}
