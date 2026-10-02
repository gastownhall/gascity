package scripts_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type ciCriticalPathWorkflow struct {
	Jobs     map[string]ciCriticalPathJob `yaml:"jobs"`
	On       yaml.Node                    `yaml:"on"`
	Env      map[string]string            `yaml:"env"`
	Defaults ciCriticalPathDefaults       `yaml:"defaults"`
}

type ciCriticalPathDefaults struct {
	Run struct {
		WorkingDirectory string `yaml:"working-directory"`
		Shell            string `yaml:"shell"`
	} `yaml:"run"`
}

type ciCriticalPathJob struct {
	Name            string                    `yaml:"name"`
	If              string                    `yaml:"if"`
	RunsOn          string                    `yaml:"runs-on"`
	Needs           ciCriticalPathNeeds       `yaml:"needs"`
	Outputs         map[string]string         `yaml:"outputs"`
	Steps           []ciCriticalPathStep      `yaml:"steps"`
	Strategy        ciCriticalPathJobStrategy `yaml:"strategy"`
	ContinueOnError bool                      `yaml:"continue-on-error"`
	Env             map[string]string         `yaml:"env"`
	Defaults        ciCriticalPathDefaults    `yaml:"defaults"`
}

type ciCriticalPathJobStrategy struct {
	FailFast *bool                   `yaml:"fail-fast"`
	Matrix   ciCriticalPathJobMatrix `yaml:"matrix"`
}

type ciCriticalPathJobMatrix struct {
	Include []ciCriticalPathMatrixEntry `yaml:"include"`
	Shard   []int                       `yaml:"shard"`
	Keys    []string                    `yaml:"-"`
}

type ciCriticalPathMatrixEntry struct {
	ShardName      string `yaml:"shard_name"`
	Command        string `yaml:"command"`
	TimeoutMinutes int    `yaml:"timeout_minutes"`
}

type ciCriticalPathNeeds []string

type ciCriticalPathStep struct {
	Name             string            `yaml:"name"`
	ID               string            `yaml:"id"`
	If               string            `yaml:"if"`
	Run              string            `yaml:"run"`
	Uses             string            `yaml:"uses"`
	ContinueOnError  bool              `yaml:"continue-on-error"`
	Env              map[string]string `yaml:"env"`
	With             map[string]string `yaml:"with"`
	WorkingDirectory string            `yaml:"working-directory"`
	Shell            string            `yaml:"shell"`
}

const cmdGCProcessExtraTestEnv = `GO_TEST_TIMING_FILE="$${GO_TEST_TIMING_FILE}" GO_TEST_TIMING_NAME="$${GO_TEST_TIMING_NAME}" GO_TEST_TIMING_VARIANT="$${GO_TEST_TIMING_VARIANT}" GO_TEST_RUNNER_LABEL="$${GO_TEST_RUNNER_LABEL}" GC_TEST_FAILURE_ARTIFACT_DIR="$${GC_TEST_FAILURE_ARTIFACT_DIR}" GITHUB_SHA="$${GITHUB_SHA}" GITHUB_WORKFLOW="$${GITHUB_WORKFLOW}" GITHUB_RUN_ID="$${GITHUB_RUN_ID}" GITHUB_RUN_ATTEMPT="$${GITHUB_RUN_ATTEMPT}" GITHUB_JOB="$${GITHUB_JOB}" RUNNER_NAME="$${RUNNER_NAME}" RUNNER_OS="$${RUNNER_OS}" RUNNER_ARCH="$${RUNNER_ARCH}"`

func TestWorkerCorePhase2RunsUnderBazel(t *testing.T) {
	makefile, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}

	recipe := regexp.MustCompile(`(?m)^test-worker-core-phase2-all:\n((?:\t[^\n]+\n?)+)`).FindStringSubmatch(string(makefile))
	if len(recipe) != 2 {
		t.Fatal("Makefile has no test-worker-core-phase2-all target")
	}
	lines := strings.Split(strings.TrimSuffix(recipe[1], "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimPrefix(lines[i], "\t")
	}
	wantCommands := []string{
		`$(TEST_ENV) PROFILE="$${PROFILE-}" GC_WORKER_REPORT_DIR="$${GC_WORKER_REPORT_DIR-}" go test -count=1 ./internal/worker/workertest ./internal/runtime/tmux -run '^TestPhase2'`,
		`$(TEST_ENV) PROFILE="$${PROFILE-}" GC_WORKER_REPORT_DIR="$${GC_WORKER_REPORT_DIR-}" go test -count=1 -tags integration ./cmd/gc -run '^TestPhase2(StartupMaterialization|InitialInputDelivery|InputResultFailureClassification|WorkerCoreRealTransportProof)$$'`,
	}
	if !slices.Equal(lines, wantCommands) {
		t.Fatalf("test-worker-core-phase2-all commands:\n%q\nwant exactly:\n%q", lines, wantCommands)
	}

	// CI runs the conformance under Bazel only, with PROFILE unset so every
	// profile runs (see the note in ci.yml where the per-profile jobs were).
	wf := readCriticalPathWorkflow(t, "ci.yml")
	for name, job := range wf.Jobs {
		for _, step := range job.Steps {
			if strings.Contains(step.Run, "make test-worker-core") {
				t.Errorf("ci.yml job %s runs %q; worker-core conformance runs under Bazel", name, strings.TrimSpace(step.Run))
			}
		}
		if strings.Contains(job.Name, "Worker core") {
			t.Errorf("ci.yml job %s (%q) is a per-profile worker-core job", name, job.Name)
		}
	}
}

// cmd/gc's process suite runs under Bazel only, for every PR, fork ones
// included: //cmd/gc:gc_test in //test:integration_packages
// (tools/bazel/integration_suite.py lists it), which bazel.yml's gating
// integration-packages lane runs under --config=integration
// (GC_FAST_UNIT=0). No go-test cmd-gc-process job remains (ga-96smfk.50).
func TestCmdGCProcessSuiteRunsInTheBazelIntegrationLane(t *testing.T) {
	root := repoRoot(t)
	if _, ok := readCriticalPathWorkflow(t, "ci.yml").Jobs["cmd-gc-process"]; ok {
		t.Error("CI workflow has a cmd-gc-process go-test job again; bazel.yml's integration-packages lane runs that suite for every PR")
	}
	bazelrc, err := os.ReadFile(filepath.Join(root, ".bazelrc"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^test:integration --test_env=GC_FAST_UNIT=0$`).Match(bazelrc) {
		t.Error(".bazelrc test:integration does not set GC_FAST_UNIT=0; gc_test would skip the process suite")
	}
	bazelYML, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "bazel.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bazelYML), `"cmd":"test --config=ci --config=integration-packages --keep_going //test:integration_packages`) {
		t.Error("bazel.yml has no integration-packages lane running //test:integration_packages under --config=integration-packages")
	}
	if !regexp.MustCompile(`(?m)^test:integration-packages --config=integration$`).Match(bazelrc) {
		t.Error(".bazelrc test:integration-packages does not include --config=integration; the lane would skip the process suite")
	}
}

func TestProductMetricsTesthookProfileIsFocusedAndRequired(t *testing.T) {
	root := repoRoot(t)
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	const owners = "TestProductMetricsTaggedBinaryProcessContracts|TestProductMetricsTesthookEndpointAcceptsOnlyLoopbackHTTPS|TestProductMetricsTaggedRunnerReadsInjectionOnlyAtInvocation|TestProductMetricsTesthookCAReadIsBounded|TestProductMetricsTaggedProcessFixtureIsEnabled|TestProductMetricsTestOnlyCensusEscapeIsNarrow|TestProductMetricsControlPTYPeer"
	focusedRecipe := regexp.MustCompile(`(?m)^test-productmetrics-testhook:\n\t([^\n]+)$`).FindStringSubmatch(string(makefile))
	if len(focusedRecipe) != 2 {
		t.Fatal("Makefile has no single-command test-productmetrics-testhook target")
	}
	for _, marker := range []string{
		"scripts/go-test-observable test-productmetrics-testhook --",
		"-tags productmetrics_testhook",
		"-count=1",
		"-run '^(" + owners + ")$$'",
		"./cmd/gc",
	} {
		if !strings.Contains(focusedRecipe[1], marker) {
			t.Errorf("test-productmetrics-testhook recipe missing %q:\n%s", marker, focusedRecipe[1])
		}
	}
	serialRecipe := regexp.MustCompile(`(?m)^test-cmd-gc-process:\n((?:\t[^\n]+\n)+)`).FindStringSubmatch(string(makefile))
	if len(serialRecipe) != 2 || !strings.Contains(serialRecipe[1], "$(MAKE) test-productmetrics-testhook") {
		t.Errorf("serial test-cmd-gc-process must retain the focused tagged profile")
	}

	localRunner, err := os.ReadFile(filepath.Join(root, "scripts", "test-local-parallel"))
	if err != nil {
		t.Fatal(err)
	}
	localText := string(localRunner)
	if !strings.Contains(localText, `add_job "productmetrics-testhook" "make test-productmetrics-testhook"`) {
		t.Error("local parallel runner has no focused productmetrics-testhook jobspec")
	}
	if got := strings.Count(localText, "add_productmetrics_testhook_job"); got != 3 {
		t.Errorf("local productmetrics-testhook helper references = %d, want definition plus cmd-gc-process and full", got)
	}

	// CI runs the profile under Bazel only (bazel.yml's unit lane, fork PRs
	// included): gc_test built with the tag, selecting exactly the Makefile's
	// owners.
	wf := readCriticalPathWorkflow(t, "ci.yml")
	for name, job := range wf.Jobs {
		for _, step := range job.Steps {
			if strings.Contains(step.Run, "test-productmetrics-testhook") {
				t.Errorf("ci.yml job %s runs %q; the tagged profile is //cmd/gc:gc_productmetrics_testhook_test", name, strings.TrimSpace(step.Run))
			}
		}
	}
	build, err := os.ReadFile(filepath.Join(root, "cmd", "gc", "BUILD.bazel"))
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?ms)^go_variant_test\(\n    name = "gc_productmetrics_testhook_test",\n.*?^\)`).FindString(string(build))
	for _, want := range []string{
		`test = ":gc_test",`,
		`gotags = ["productmetrics_testhook"],`,
		`args = ["-test.run=^(` + owners + `)$$"],`,
	} {
		if !strings.Contains(rule, want) {
			t.Errorf("gc_productmetrics_testhook_test lacks %s:\n%s", want, rule)
		}
	}
	if strings.Contains(rule, "manual") {
		t.Errorf("gc_productmetrics_testhook_test must run in //...:\n%s", rule)
	}

	macJob := readCriticalPathWorkflow(t, "mac-regression.yml").Jobs["mac-cmd-gc-process"]
	var macTaggedSteps []ciCriticalPathStep
	for _, step := range macJob.Steps {
		if strings.TrimSpace(step.Run) == "make test-productmetrics-testhook" {
			macTaggedSteps = append(macTaggedSteps, step)
		}
	}
	if len(macTaggedSteps) != 1 || macTaggedSteps[0].If != "${{ matrix.shard == 6 }}" {
		t.Errorf("Mac tagged profile steps = %v, want one execution on historical shard 6", macTaggedSteps)
	}
}

func TestCmdGCProcessTimingEnvCrossesMakeIsolation(t *testing.T) {
	fixture := newGoTestShardFixture(t)
	timingDir := filepath.Join(fixture.tmpDir, "timing artifacts")
	if err := os.Mkdir(timingDir, 0o755); err != nil {
		t.Fatalf("create timing directory: %v", err)
	}
	timingFile := filepath.Join(timingDir, "cmd gc process.json")

	cmd := makeCommand(
		"test-cmd-gc-process-shard",
		"CMD_GC_PROCESS_SHARD=1",
		"CMD_GC_PROCESS_TOTAL=2",
		"EXTRA_TEST_ENV="+cmdGCProcessExtraTestEnv,
	)
	cmd.Dir = fixture.repoRoot
	cmd.Env = []string{
		"PATH=" + fixture.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + fixture.homeDir,
		"SHELL=/bin/sh",
		"LANG=C.UTF-8",
		"TMPDIR=" + fixture.tmpDir,
		"GC_TEST_NO_SLICE=1",
		"SYS_USR_CGO_FALLBACK=0",
		"GO_TEST_TIMING_FILE=" + timingFile,
		"GO_TEST_TIMING_NAME=cmd-gc-process-1-of-2",
		"GO_TEST_TIMING_VARIANT=linux default",
		"GO_TEST_RUNNER_LABEL=blacksmith 32 vcpu",
		"GO_TEST_RUNNER_CPU_COUNT=99",
		"GITHUB_SHA=abc123",
		"GITHUB_WORKFLOW=CI workflow with spaces",
		"GITHUB_RUN_ID=77",
		"GITHUB_RUN_ATTEMPT=2",
		"GITHUB_JOB=cmd gc process",
		"RUNNER_NAME=runner name with spaces",
		"RUNNER_OS=Linux",
		"RUNNER_ARCH=X64",
	}
	status, output := runShardCommand(t, cmd)
	if status == 0 || !strings.Contains(string(output), "Error 23") {
		t.Fatalf("make status = %d, want product failure 23 to remain authoritative\n%s", status, output)
	}

	data, err := os.ReadFile(timingFile)
	if err != nil {
		t.Fatalf("read timing artifact after Make isolation: %v\n%s", err, output)
	}
	var artifact observableTimingArtifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("decode timing artifact after Make isolation: %v\n%s", err, data)
	}
	if artifact.ShardID != "cmd-gc-process-1-of-2" || artifact.Variant != "linux default" {
		t.Fatalf("timing identity after Make isolation = shard %q variant %q", artifact.ShardID, artifact.Variant)
	}
	if artifact.CommitSHA != "abc123" || artifact.Workflow != "CI workflow with spaces" || artifact.RunID != "77" || artifact.RunAttempt != "2" || artifact.Job != "cmd gc process" {
		t.Fatalf("timing run metadata after Make isolation = %+v", artifact)
	}
	wantRunner := observableTimingRunner{
		Label: "blacksmith 32 vcpu", Name: "runner name with spaces", OS: "Linux", Arch: "X64", CPUCount: 16,
	}
	if artifact.Runner != wantRunner {
		t.Fatalf("timing runner after Make isolation = %+v, want %+v", artifact.Runner, wantRunner)
	}
}

func TestPRTestJobsInstallOnlyRuntimeDependencies(t *testing.T) {
	wf := readCriticalPathWorkflow(t, advisoryProbesWorkflowFile)

	for _, jobName := range []string{
		"contract-radar-bd-head",
	} {
		job, ok := wf.Jobs[jobName]
		if !ok {
			t.Fatalf("%s has no %s job", advisoryProbesWorkflowFile, jobName)
		}
		for _, step := range job.Steps {
			if !strings.Contains(step.Uses, "setup-gascity-ubuntu") {
				continue
			}
			if step.With["install-claude-cli"] != "false" {
				t.Errorf("%s installs a live Claude CLI even though PR tests use controlled providers", jobName)
			}
		}
	}
}

func TestAcceptanceJobsUseOnlyTheirHermeticProviderSetup(t *testing.T) {
	probes := readCriticalPathWorkflow(t, advisoryProbesWorkflowFile)

	// The prev/current bd contract cells run under Bazel
	// (scripts/bd_contract_pins_test.go); the advisory bd main HEAD radar is
	// the one contract job left in a workflow, advisory-probes.yml.
	providerSetupMarker := map[string]string{
		"contract-radar-bd-head": "go -C \"$src\" build",
	}
	for _, jobName := range []string{"contract-radar-bd-head"} {
		job, ok := probes.Jobs[jobName]
		if !ok {
			t.Fatalf("%s has no %s job", advisoryProbesWorkflowFile, jobName)
		}
		var hasSetupGo bool
		providerSetupIndex := -1
		acceptanceIndex := -1
		for i, step := range job.Steps {
			if strings.Contains(step.Uses, "setup-gascity-ubuntu") {
				t.Errorf("%s uses full-stack setup even though Tier A selects file, subprocess, and skipped-Dolt providers", jobName)
			}
			if strings.Contains(step.Uses, "actions/setup-go") {
				hasSetupGo = true
			}
			if strings.Contains(step.Run, providerSetupMarker[jobName]) {
				providerSetupIndex = i
			}
			if strings.Contains(step.Run, "make test-bd-cli-contract") {
				acceptanceIndex = i
			}
			if strings.TrimSpace(step.Run) == "make test-acceptance-go" {
				t.Errorf("%s step %q repeats broad Tier A instead of the focused bd contract", jobName, step.Name)
			}
		}
		if !hasSetupGo {
			t.Errorf("%s must install the pinned Go toolchain", jobName)
		}
		if providerSetupIndex < 0 {
			t.Errorf("%s does not prepare its bd contract provider", jobName)
		}
		if acceptanceIndex < 0 {
			t.Errorf("%s does not run the Tier A acceptance contract", jobName)
		} else if providerSetupIndex > acceptanceIndex {
			t.Errorf("%s prepares bd at step %d after acceptance at step %d, allowing contract tests to skip", jobName, providerSetupIndex, acceptanceIndex)
		}
	}

	// Tier A runs under Bazel only: bazel.yml's acceptance lane
	// (//test/acceptance:acceptance_test and :acceptance_solo_tests) and its
	// untagged helpers in the unit lane.
	for _, file := range []string{"ci.yml", advisoryProbesWorkflowFile} {
		for jobName, job := range readCriticalPathWorkflow(t, file).Jobs {
			for _, step := range job.Steps {
				if strings.Contains(step.Run, "test-acceptance") {
					t.Errorf("%s %s step %q runs %q; Tier A is bazel.yml's acceptance lane", file, jobName, step.Name, strings.TrimSpace(step.Run))
				}
			}
		}
	}
}

func TestAcceptanceTargetsSeparateTierAFromExternalBdContracts(t *testing.T) {
	root := repoRoot(t)
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	makeText := string(makefile)
	if !strings.Contains(makeText, "test-bd-cli-contract:") {
		t.Fatal("Makefile has no focused test-bd-cli-contract target")
	}
	wantTests := []string{"TestBdBasicCRUD", "TestBdDependencies", "TestBdDestructive", "TestBdWorkflow"}
	for _, testName := range wantTests {
		if !strings.Contains(makeText, testName) {
			t.Errorf("focused bd contract target does not name %s", testName)
		}
	}
	for _, marker := range []string{
		"command -v bd",
		"-tags acceptance_bd_contract",
		"-count=1",
		"-run '^(TestBdBasicCRUD|TestBdDependencies|TestBdDestructive|TestBdWorkflow)$$'",
		"./test/acceptance",
	} {
		if !strings.Contains(makeText, marker) {
			t.Errorf("focused bd contract target is missing %q", marker)
		}
	}

	contractTest, err := os.ReadFile(filepath.Join(root, "test", "acceptance", "beads_cli_contract_test.go"))
	if err != nil {
		t.Fatalf("read beads CLI contract test: %v", err)
	}
	firstLine, _, _ := strings.Cut(string(contractTest), "\n")
	if firstLine != "//go:build acceptance_bd_contract" {
		t.Fatalf("beads CLI contract build constraint = %q, want focused acceptance_bd_contract tag", firstLine)
	}
	matches := regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(t \*testing\.T\)`).FindAllStringSubmatch(string(contractTest), -1)
	gotTests := make([]string, 0, len(matches))
	for _, match := range matches {
		gotTests = append(gotTests, match[1])
	}
	if !slices.Equal(gotTests, wantTests) {
		t.Fatalf("bd contract tests = %v, want focused manifest %v", gotTests, wantTests)
	}
}

func TestMacAcceptanceRetainsExternalBdContract(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")
	job := wf.Jobs["mac-acceptance"]
	var runsTierA, runsBDContract bool
	for _, step := range job.Steps {
		runsTierA = runsTierA || strings.TrimSpace(step.Run) == "make test-acceptance-go"
		runsBDContract = runsBDContract || strings.TrimSpace(step.Run) == "make test-bd-cli-contract"
	}
	if !runsTierA {
		t.Error("Mac acceptance must retain hermetic Tier A")
	}
	if !runsBDContract {
		t.Error("Mac acceptance must retain the external bd CLI contract split from Tier A")
	}
}

// TestMacRegressionGateCentralizesTierRouting asserts the centralized
// `gate` job (ga-hd99jq D1 / ga-n7ef4e): it always runs (no `if:`, so an
// all-skipped workflow run can no longer happen) and computes one reason
// string plus the three tier booleans other jobs key off of. It branches on
// schedule, workflow_dispatch (full/needs-mac/smoke), pull_request and
// merge_group. A pull request is routed by its label and base branch,
// whatever its diff, so the gate has no paths-filter step, and its decision
// reads only the event payload, so the gate checks nothing out.
func TestMacRegressionGateCentralizesTierRouting(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")

	gate, ok := wf.Jobs["gate"]
	if !ok {
		t.Fatal("mac-regression workflow has no centralized gate job")
	}
	if !slices.Contains(gate.Needs, "runner-policy") {
		t.Errorf("gate needs = %v, want runner-policy", gate.Needs)
	}
	if strings.TrimSpace(gate.If) != "" {
		t.Errorf("gate if = %q, want no condition — the gate itself must always run so every tier job and the summary can read its outputs", strings.TrimSpace(gate.If))
	}
	const gateRunner = "${{ needs.runner-policy.outputs.runner_2vcpu }}"
	if gate.RunsOn != gateRunner {
		t.Errorf("gate runs-on = %q, want %q (routing decision is cheap, keep it off macOS runners)", gate.RunsOn, gateRunner)
	}

	wantOutputs := map[string]string{
		"run_smoke":           "${{ steps.gate.outputs.run_smoke }}",
		"run_full":            "${{ steps.gate.outputs.run_full }}",
		"run_review_formulas": "${{ steps.gate.outputs.run_review_formulas }}",
		"reason":              "${{ steps.gate.outputs.reason }}",
	}
	for name, want := range wantOutputs {
		if got := gate.Outputs[name]; got != want {
			t.Errorf("gate output %s = %q, want %q", name, got, want)
		}
	}

	var decideStep ciCriticalPathStep
	var hasDecide bool
	for _, step := range gate.Steps {
		if strings.HasPrefix(step.Uses, "actions/checkout@") {
			t.Errorf("gate step %q checks out %q; the routing decision reads only the event payload", step.Name, step.With["ref"])
		}
		if step.ID == "gate" {
			decideStep, hasDecide = step, true
		}
	}
	if !hasDecide {
		t.Fatal("gate job has no routing-decision step (id: gate)")
	}

	wantDecideEnv := map[string]string{
		"EVENT_NAME":     "${{ github.event_name }}",
		"SUITE_INPUT":    "${{ inputs.suite }}",
		"PR_HEAD_REPO":   "${{ github.event.pull_request.head.repo.full_name }}",
		"PR_DRAFT":       "${{ github.event.pull_request.draft }}",
		"NEEDS_LABEL":    "${{ contains(github.event.pull_request.labels.*.name, 'needs-mac') }}",
		"BASE_REF":       "${{ github.base_ref }}",
		"DEFAULT_BRANCH": "${{ github.event.repository.default_branch }}",
	}
	for name, want := range wantDecideEnv {
		if got := decideStep.Env[name]; got != want {
			t.Errorf("gate decision step env %s = %q, want %q", name, got, want)
		}
	}

	// Every trigger path the exit_contract enumerates must be handled so the
	// refactor preserves today's per-job run/skip outcome exactly.
	for _, marker := range []string{
		`"$EVENT_NAME" == "schedule"`,
		`run_smoke=true; run_full=true; run_review_formulas=true`,
		`"$EVENT_NAME" == "workflow_dispatch"`,
		`case "$SUITE_INPUT" in`,
		`needs-mac)`,
		`"$EVENT_NAME" == "pull_request"`,
		`"$PR_HEAD_REPO" != "${{ github.repository }}"`,
		`"$PR_DRAFT" == "true"`,
		`"$NEEDS_LABEL" == "true"`,
		`"$BASE_REF" != "$DEFAULT_BRANCH"`,
		`"$EVENT_NAME" == "merge_group"`,
		`reason="merge_group: not a required check, no tier run"`,
		`echo "run_smoke=$run_smoke"`,
		`echo "run_full=$run_full"`,
		`echo "run_review_formulas=$run_review_formulas"`,
		`echo "reason=$reason"`,
	} {
		if !strings.Contains(decideStep.Run, marker) {
			t.Errorf("gate decision step run script missing %q", marker)
		}
	}

	// An unrecognized (or default) $SUITE_INPUT on a manual dispatch must
	// still run the smoke tier, not silently run nothing — run_smoke must
	// be set unconditionally before the case statement, not only inside
	// specific case branches, so the catch-all `*)` arm inherits it too.
	const dispatchMarker = `"$EVENT_NAME" == "workflow_dispatch" ]]; then`
	dispatchIdx := strings.Index(decideStep.Run, dispatchMarker)
	if dispatchIdx < 0 {
		t.Fatal("gate decision step run script missing workflow_dispatch branch")
	}
	afterDispatch := decideStep.Run[dispatchIdx+len(dispatchMarker):]
	caseIdx := strings.Index(afterDispatch, `case "$SUITE_INPUT" in`)
	if caseIdx < 0 {
		t.Fatal("gate decision step run script missing case statement in workflow_dispatch branch")
	}
	if preCase := afterDispatch[:caseIdx]; !strings.Contains(preCase, "run_smoke=true") {
		t.Errorf("gate decision step workflow_dispatch branch does not set run_smoke=true before the case statement (preamble %q) — an unrecognized suite input must still default to the smoke tier", preCase)
	}
}

// TestMacRegressionTierJobsGateOnCentralizedOutputs asserts every tier job
// collapses its duplicated multi-line if: into a single check against the
// gate job's own output (ga-hd99jq D1) — a refactor of how the decision is
// computed, not a change to which jobs run when.
func TestMacRegressionTierJobsGateOnCentralizedOutputs(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")

	tests := []struct {
		job    string
		wantIf string
	}{
		{"mac-quality", "needs.gate.outputs.run_smoke == 'true'"},
		{"mac-unit", "needs.gate.outputs.run_smoke == 'true'"},
		{"mac-cmd-gc-process", "needs.gate.outputs.run_smoke == 'true'"},
		{"mac-acceptance", "needs.gate.outputs.run_smoke == 'true'"},
		{"mac-cover", "needs.gate.outputs.run_full == 'true'"},
		{"mac-integration-packages", "needs.gate.outputs.run_full == 'true'"},
		{"mac-integration-bdstore", "needs.gate.outputs.run_full == 'true'"},
		{"mac-integration-rest", "needs.gate.outputs.run_full == 'true'"},
		{"mac-integration-review-formulas", "needs.gate.outputs.run_review_formulas == 'true'"},
	}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			job, ok := wf.Jobs[tt.job]
			if !ok {
				t.Fatalf("mac-regression workflow has no %s job", tt.job)
			}
			if !slices.Contains(job.Needs, "gate") {
				t.Errorf("%s needs = %v, want gate", tt.job, job.Needs)
			}
			if got := strings.TrimSpace(job.If); got != tt.wantIf {
				t.Errorf("%s if = %q, want exactly %q (single gate-output check, not a duplicated inline expression)", tt.job, got, tt.wantIf)
			}
		})
	}
}

// TestMacRegressionSummaryAlwaysRunsAndReadsGateResult is the core
// signal-integrity fix (ga-wecoe1, ga-hd99jq F1/F2): the summary job must
// never itself be skipped, or an all-skipped run reports green. Its if:
// becomes bare always(), and it must read the gate job's own result/outputs
// rather than re-evaluating the trigger — the fleet's D5 rule.
func TestMacRegressionSummaryAlwaysRunsAndReadsGateResult(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")
	job, ok := wf.Jobs["mac-regression-summary"]
	if !ok {
		t.Fatal("mac-regression workflow has no mac-regression-summary job")
	}

	if got := strings.TrimSpace(job.If); got != "always()" {
		t.Errorf("mac-regression-summary if = %q, want bare always() so the summary itself is never skipped (D5: an all-skipped run must not report green)", got)
	}
	if !slices.Contains(job.Needs, "gate") {
		t.Errorf("mac-regression-summary needs = %v, want gate", job.Needs)
	}

	var summarize ciCriticalPathStep
	var found bool
	for _, step := range job.Steps {
		if step.Name == "Summarize" {
			summarize, found = step, true
		}
	}
	if !found {
		t.Fatal("mac-regression-summary has no Summarize step")
	}

	wantEnv := map[string]string{
		"GATE_RESULT": "${{ needs.gate.result }}",
		"RUN_SMOKE":   "${{ needs.gate.outputs.run_smoke }}",
		"REASON":      "${{ needs.gate.outputs.reason }}",
	}
	for name, want := range wantEnv {
		if got := summarize.Env[name]; got != want {
			t.Errorf("Summarize env %s = %q, want %q", name, got, want)
		}
	}

	for _, marker := range []string{
		`"${GATE_RESULT}" != "success"`,
		`"${RUN_SMOKE}" != "true"`,
		`Mac Regression: not requested`,
	} {
		if !strings.Contains(summarize.Run, marker) {
			t.Errorf("Summarize run script missing %q (gate-failed / not-requested branch from the exit_contract)", marker)
		}
	}
}

// TestMacRegressionHeaderCommentDescribesCentralizedGate asserts the file
// header (originally documenting "each job copies the expression; keep them
// in sync") is updated to describe the centralized-gate shape that removes
// that exact duplication.
func TestMacRegressionHeaderCommentDescribesCentralizedGate(t *testing.T) {
	path := filepath.Join(repoRoot(t), ".github", "workflows", "mac-regression.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	content := string(body)
	if strings.Contains(content, "each job copies the") {
		t.Error("mac-regression.yml header comment still describes the old per-job duplicated if: expression — update it to describe the centralized gate job")
	}
	if !strings.Contains(content, "gate") {
		t.Error("mac-regression.yml header comment should describe the centralized gate job")
	}
}

// TestLintAndVetRunAsNogoInBazel pins where lint and vet gate: nogo
// (//tools/nogo) validates every Go compile in bazel.yml's lanes, so no ci.yml
// or advisory-probes.yml job runs golangci-lint or go vet a second time.
func TestLintAndVetRunAsNogoInBazel(t *testing.T) {
	for _, file := range []string{"ci.yml", advisoryProbesWorkflowFile} {
		for jobName, job := range readCriticalPathWorkflow(t, file).Jobs {
			for _, step := range job.Steps {
				run := step.Run
				for _, legacy := range []string{"make lint", "make vet", "golangci-lint", "go vet"} {
					if strings.Contains(run, legacy) {
						t.Errorf("%s %s step %q runs %q; lint and vet are nogo in the Bazel build", file, jobName, step.Name, legacy)
					}
				}
			}
		}
	}

	module, err := os.ReadFile(filepath.Join(repoRoot(t), "MODULE.bazel"))
	if err != nil {
		t.Fatalf("read MODULE.bazel: %v", err)
	}
	if !strings.Contains(string(module), "go_sdk.nogo(") || !strings.Contains(string(module), `nogo = "//tools/nogo"`) {
		t.Error(`MODULE.bazel must register //tools/nogo with go_sdk.nogo; without it lint and vet gate nowhere`)
	}
}

// TestCheckAndCIRequiredFanInTheGatingJobs: the main ruleset requires
// "Check" and branch protection (and the hotfix/release ruleset) "CI /
// required". With every suite under Bazel, both fan in exactly the jobs
// rbe-west cannot run, allowing only the path-gated ones to skip.
func TestCheckAndCIRequiredFanInTheGatingJobs(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	gating := []string{"runner-policy", "changes", "credential-provider-windows", "pack-gate", "windows-lane", "windows-lane-test"}
	for jobName, want := range map[string]struct {
		name  string
		needs []string
	}{
		"check":       {"Check", gating},
		"ci-required": {"CI / required", append([]string{"check"}, gating...)},
	} {
		job, ok := wf.Jobs[jobName]
		if !ok {
			t.Errorf("ci.yml has no %s job", jobName)
			continue
		}
		if job.Name != want.name {
			t.Errorf("ci.yml %s name = %q, want the required check name %q", jobName, job.Name, want.name)
		}
		if got, wantNeeds := slices.Sorted(slices.Values(job.Needs)), slices.Sorted(slices.Values(want.needs)); !slices.Equal(got, wantNeeds) {
			t.Errorf("ci.yml %s needs = %v, want %v", jobName, got, wantNeeds)
		}
		if job.If != "${{ always() }}" {
			t.Errorf("ci.yml %s if = %q, want ${{ always() }} so a failed or skipped dependency is evaluated, never skipped into a pass", jobName, job.If)
		}
		var allowsPathGatedSkips bool
		for _, step := range job.Steps {
			if strings.Contains(step.Run, `allow_skipped = {"credential-provider-windows", "pack-gate"}`) {
				allowsPathGatedSkips = true
			}
		}
		if !allowsPathGatedSkips {
			t.Errorf("ci.yml %s must allow exactly the path-gated credential-provider-windows and pack-gate to skip", jobName)
		}
	}
}

// TestCIWorkflowRunsNoBazelCoveredSuite: every build and test of this tree
// runs under Bazel (bazel.yml's lanes, bazel-nightly.yml). ci.yml keeps
// only the gating jobs rbe-west cannot run -- the Windows credential-provider
// tests (no Windows workers), the Windows lane's cross-compiles and native
// tests, and the pack gate's live registry checks --
// plus routing and the two required fan-ins; advisory-probes.yml holds the
// advisory live probes of upstream HEADs and their routing. A new job in
// either needs a reason it cannot be a Bazel target.
func TestCIWorkflowRunsNoBazelCoveredSuite(t *testing.T) {
	for file, want := range map[string][]string{
		"ci.yml": {
			"runner-policy", "changes", // routing
			"credential-provider-windows", // no Windows workers
			"pack-gate",                   // live registry and pin provenance
			"windows-lane",                // GOOS=windows/darwin cross-compiles; rbe-west builds Linux only
			"windows-lane-test",           // no Windows workers
			"check", "ci-required",        // required fan-ins
		},
		advisoryProbesWorkflowFile: {
			"route",                              // routing
			"contract-radar-bd-head", "mcp-mail", // advisory live upstream probes
		},
	} {
		wf := readCriticalPathWorkflow(t, file)
		got := slices.Sorted(maps.Keys(wf.Jobs))
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s jobs = %v, want %v", file, got, slices.Sorted(slices.Values(want)))
		}
		for jobName, job := range wf.Jobs {
			for _, step := range job.Steps {
				for _, covered := range []string{
					"test-acceptance",        // bazel.yml acceptance lane
					"test-cover",             // bazel-nightly.yml coverage -> Codecov
					"test-integration-shard", // integration-packages/-smoke lanes, nightly integration
					"openapi-breaking",       // //cmd/openapi-breaking:openapi-breaking_test
					"goreleaser",             // //:goreleaser_check_test
				} {
					if strings.Contains(step.Run, covered) || strings.Contains(step.Uses, covered) {
						t.Errorf("%s %s step %q runs %q, which Bazel covers", file, jobName, step.Name, covered)
					}
				}
			}
		}
	}
	ci := readCriticalPathWorkflow(t, "ci.yml")
	for _, job := range []string{"credential-provider-windows", "windows-lane-test"} {
		if runner := ci.Jobs[job].RunsOn; runner != "${{ needs.runner-policy.outputs.runner_windows }}" {
			t.Errorf("%s runs-on = %q, want runner_policy.py's Blacksmith Windows runner", job, runner)
		}
	}
}

// TestBdStoreConformanceGetsItsOwnIntegrationShard guards the lane split ruled
// on ga-oh86kw. Un-skipped, TestBdStoreConformance costs about as much as the
// whole 15-minute budget the bdstore row was sized for while it was skipped, so
// it runs as a matrix row of its own and keeps the normal budget: a lane that
// cannot hold it within 15 minutes is split by subtest, never given a longer
// timeout. The other BdStore tests stay in the original bdstore row. Every
// workflow that runs the bdstore shard in a matrix keeps the conformance suite,
// or dropping the row would silently remove the suite from that workflow. The
// gating Bazel lane selects the suite through .bazelrc's integration-smoke
// filter, which TestIntegrationSmokeLaneMatchesShardScript keeps equal to the
// shard script.
func TestBdStoreConformanceGetsItsOwnIntegrationShard(t *testing.T) {
	const normalBudgetMinutes = 15
	for _, tt := range []struct{ workflow, job string }{
		{"rc-gate.yml", "ubuntu_integration_shards"},
	} {
		t.Run(tt.workflow, func(t *testing.T) {
			wf := readCriticalPathWorkflow(t, tt.workflow)
			rows := map[string][]ciCriticalPathMatrixEntry{}
			for _, entry := range wf.Jobs[tt.job].Strategy.Matrix.Include {
				rows[entry.ShardName] = append(rows[entry.ShardName], entry)
			}
			for shard, wantCommand := range map[string]string{
				"bdstore":             "make test-integration-bdstore",
				"bdstore-conformance": "make test-integration-bdstore-conformance",
			} {
				got := rows[shard]
				if len(got) != 1 {
					t.Errorf("%s %s matrix has %d %q rows, want exactly one", tt.workflow, tt.job, len(got), shard)
					continue
				}
				if got[0].Command != wantCommand {
					t.Errorf("%s %q row runs %q, want %q", tt.workflow, shard, got[0].Command, wantCommand)
				}
			}
			if conformance := rows["bdstore-conformance"]; len(conformance) == 1 {
				if minutes := conformance[0].TimeoutMinutes; minutes < 1 || minutes > normalBudgetMinutes {
					t.Errorf("%s bdstore-conformance timeout_minutes = %d, want 1..%d: split the lane by subtest instead of raising the budget", tt.workflow, minutes, normalBudgetMinutes)
				}
			}
		})
	}
}

// TestMacBdStoreLaneRunsTheConformanceSuite keeps the best-effort Mac BdStore
// lane running the conformance suite after the shard split. That lane is the
// only BdStore check on macOS, and it has no row-per-shard matrix: its single
// shard step must name both Make targets.
func TestMacBdStoreLaneRunsTheConformanceSuite(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")
	job, ok := wf.Jobs["mac-integration-bdstore"]
	if !ok {
		t.Fatal("mac-regression workflow has no mac-integration-bdstore job")
	}
	var shardRuns []string
	for _, step := range job.Steps {
		if step.ID == "shard" {
			shardRuns = append(shardRuns, step.Run)
		}
	}
	if len(shardRuns) != 1 {
		t.Fatalf("mac-integration-bdstore has %d steps with id shard, want one", len(shardRuns))
	}
	words := strings.Fields(shardRuns[0])
	for _, target := range []string{"test-integration-bdstore", "test-integration-bdstore-conformance"} {
		if !slices.Contains(words, target) {
			t.Errorf("mac-integration-bdstore shard step %q does not run make target %s", shardRuns[0], target)
		}
	}
}

// TestMakefilePhonyIntegrationTargetsAreDefined keeps the .PHONY declaration of
// the integration shard targets honest. A declared word with no rule behind it
// is a lost separator: two neighbors merged into one word, so neither real
// target is declared and a stray file with either name makes make skip it as
// up to date. Words are compared whole, because a substring match cannot see a
// merged word. The conformance targets the bdstore lane added must stay declared.
func TestMakefilePhonyIntegrationTargetsAreDefined(t *testing.T) {
	makefile, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	content := string(makefile)

	var phony []string
	for _, line := range strings.Split(content, "\n") {
		if declared, ok := strings.CutPrefix(line, ".PHONY:"); ok {
			phony = append(phony, strings.Fields(declared)...)
		}
	}

	rule := regexp.MustCompile(`(?m)^([A-Za-z0-9][^\s:=#]*)[ \t]*:([^=]|$)`)
	defined := map[string]bool{}
	for _, m := range rule.FindAllStringSubmatch(content, -1) {
		defined[m[1]] = true
	}
	for _, target := range phony {
		if strings.HasPrefix(target, "test-integration-") && !defined[target] {
			t.Errorf(".PHONY declares %q but the Makefile has no rule for it", target)
		}
	}

	for _, target := range []string{
		"test-integration-bdstore-conformance",
		"test-integration-bdstore-conformance-cover",
	} {
		if !slices.Contains(phony, target) {
			t.Errorf("%s is not declared .PHONY", target)
		}
	}
}

func (n *ciCriticalPathNeeds) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*n = []string{node.Value}
		return nil
	}
	var values []string
	if err := node.Decode(&values); err != nil {
		return err
	}
	*n = values
	return nil
}

func (m *ciCriticalPathJobMatrix) UnmarshalYAML(node *yaml.Node) error {
	type plainMatrix ciCriticalPathJobMatrix
	var decoded plainMatrix
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*m = ciCriticalPathJobMatrix(decoded)
	for i := 0; i+1 < len(node.Content); i += 2 {
		m.Keys = append(m.Keys, node.Content[i].Value)
	}
	return nil
}

func TestForkVerifyRunsOnlyInForks(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "fork-verify.yml")
	job, ok := wf.Jobs["verify"]
	if !ok {
		t.Fatal("fork-verify workflow has no verify job")
	}

	const want = "${{ github.repository != 'gastownhall/gascity' }}"
	if strings.TrimSpace(job.If) != want {
		t.Fatalf("fork verify job condition = %q, want %q so canonical PRs do not duplicate CI", job.If, want)
	}
}

func TestPackGateAddsOnlyParallelPackCoverage(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	job, ok := wf.Jobs["pack-gate"]
	if !ok {
		t.Fatal("CI workflow has no pack-gate job")
	}

	for _, need := range []string{"runner-policy", "changes"} {
		if !slices.Contains(job.Needs, need) {
			t.Errorf("pack-gate needs = %v, want routing dependency %q", job.Needs, need)
		}
	}
	if slices.Contains(job.Needs, "check") {
		t.Errorf("pack-gate needs = %v: pack checks must run alongside preflight, not after it", job.Needs)
	}

	var checksBundledPin, smokesLiveRegistry bool
	for _, step := range job.Steps {
		if strings.Contains(step.Uses, "setup-gascity-ubuntu") {
			t.Errorf("pack-gate uses full-stack setup %q for Go-only focused checks", step.Uses)
		}
		if strings.Contains(step.Run, "make test-acceptance-go") {
			t.Errorf("pack-gate step %q repeats the required preflight acceptance suite", step.Name)
		}
		if strings.Contains(step.Run, "make install-tools") {
			t.Errorf("pack-gate step %q installs tools unused by its focused checks", step.Name)
		}
		if strings.Contains(step.Run, "update-bundled-gastown-pack --check") {
			checksBundledPin = true
		}
		if strings.Contains(step.Run, "make test-pack-registry-live") {
			smokesLiveRegistry = true
		}
	}
	if !checksBundledPin {
		t.Error("pack-gate must retain the bundled-pack provenance check")
	}
	if !smokesLiveRegistry {
		t.Error("pack-gate must retain the live registry/materialization smoke test")
	}
}

func TestGoReleaserOutputCannotDirtyReleaseBuilds(t *testing.T) {
	gitignorePath := filepath.Join(repoRoot(t), ".gitignore")
	body, err := os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("read %s: %v", gitignorePath, err)
	}

	var ignoresRootDist bool
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == "/dist/" {
			ignoresRootDist = true
			break
		}
	}
	if !ignoresRootDist {
		t.Fatal("root .gitignore must contain anchored /dist/ so GoReleaser metadata cannot set vcs.modified=true")
	}
}

func TestReleasePipelinesVerifyExactBinaryMetadata(t *testing.T) {
	tests := []struct {
		name               string
		workflow           string
		job                string
		wantCommitResolver string
		wantVersionArg     string
	}{
		{
			name:               "release",
			workflow:           "release.yml",
			job:                "release",
			wantCommitResolver: `git rev-parse "${GITHUB_REF_NAME}^{commit}"`,
			wantVersionArg:     `"${GITHUB_REF_NAME#v}"`,
		},
		{
			name:               "rc gate snapshot",
			workflow:           "rc-gate.yml",
			job:                "ubuntu_goreleaser_snapshot",
			wantCommitResolver: "git rev-parse HEAD",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := readCriticalPathWorkflow(t, tt.workflow)
			job, ok := wf.Jobs[tt.job]
			if !ok {
				t.Fatalf("workflow %s has no %s job", tt.workflow, tt.job)
			}

			goreleaserIndex := -1
			ignoreCheckIndex := -1
			metadataCheckIndex := -1
			var metadataCheck ciCriticalPathStep
			for i, step := range job.Steps {
				if strings.HasPrefix(step.Uses, "goreleaser/goreleaser-action@") {
					goreleaserIndex = i
				}
				if strings.Contains(step.Run, "make check-release-dist-ignore") {
					ignoreCheckIndex = i
				}
				if step.Name == "Verify release binary metadata" {
					metadataCheckIndex = i
					metadataCheck = step
				}
			}

			if goreleaserIndex < 0 {
				t.Fatal("GoReleaser step not found")
			}
			if ignoreCheckIndex < 0 || ignoreCheckIndex >= goreleaserIndex {
				t.Fatalf("release-output ignore check index = %d, want before GoReleaser index %d", ignoreCheckIndex, goreleaserIndex)
			}
			if metadataCheckIndex <= goreleaserIndex {
				t.Fatalf("binary metadata check index = %d, want after GoReleaser index %d", metadataCheckIndex, goreleaserIndex)
			}
			if metadataCheck.ContinueOnError {
				t.Fatal("binary metadata verification must block release progression")
			}
			if !strings.Contains(metadataCheck.Run, "scripts/verify-release-binary-metadata.sh") {
				t.Fatal("binary metadata verification must use the shared checker")
			}
			if !strings.Contains(metadataCheck.Run, tt.wantCommitResolver) {
				t.Errorf("binary metadata verification does not resolve the expected commit with %q", tt.wantCommitResolver)
			}
			if tt.wantVersionArg != "" && !strings.Contains(metadataCheck.Run, tt.wantVersionArg) {
				t.Errorf("binary metadata verification does not require release version %s", tt.wantVersionArg)
			}
			if want := goreleaserGCDistPath(t); !strings.Contains(metadataCheck.Run, want) {
				t.Errorf("binary metadata verification does not check %s, where GoReleaser writes the gc build", want)
			}
		})
	}
}

// goreleaserGCDistPath returns where GoReleaser writes the linux/amd64 gc
// binary. GoReleaser names a build's dist directory after its id (defaulting
// to the project name), so renaming the gc build id silently moves the binary
// out from under the release verifiers.
func goreleaserGCDistPath(t *testing.T) string {
	t.Helper()

	path := filepath.Join(repoRoot(t), ".goreleaser.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg struct {
		ProjectName string `yaml:"project_name"`
		Builds      []struct {
			ID     string `yaml:"id"`
			Binary string `yaml:"binary"`
		} `yaml:"builds"`
	}
	if err := yaml.Unmarshal(body, &cfg); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	project := cfg.ProjectName
	if project == "" {
		project = "gascity"
	}
	for _, b := range cfg.Builds {
		if b.Binary != "gc" {
			continue
		}
		id := b.ID
		if id == "" {
			id = project
		}
		return "dist/" + id + "_linux_amd64_v1/gc"
	}
	t.Fatalf("%s has no build producing the gc binary", path)
	return ""
}

func readCriticalPathWorkflow(t *testing.T, name string) ciCriticalPathWorkflow {
	t.Helper()

	path := filepath.Join(repoRoot(t), ".github", "workflows", name)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var wf ciCriticalPathWorkflow
	if err := yaml.Unmarshal(body, &wf); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return wf
}

// Fork main branches receive every upstream fast-forward, but they do not and
// should not carry the canonical repository's cross-repository dispatch token.
// Keep that expected fork run green while preserving a hard failure if the
// canonical publisher loses its secret or dispatch permission.
func TestNotifyImageRebuildsRunsOnlyInCanonicalRepository(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "notify-image-build.yaml")
	notify, ok := wf.Jobs["notify"]
	if !ok {
		t.Fatal("notify-image-build workflow has no notify job")
	}
	if got, want := notify.If, "github.repository == 'gastownhall/gascity'"; got != want {
		t.Fatalf("notify job if = %q, want %q", got, want)
	}
}
