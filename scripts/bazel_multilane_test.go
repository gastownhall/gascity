package scripts_test

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// bazel.yml (rbe-west plan W1) is the only Bazel workflow, and its gate and
// sync-check jobs are the required checks "bazel test (side-by-side)" and
// "BUILD files in sync". These tests pin its triggers, execution modes,
// lanes, permissions and gate, keep each required name on exactly one job
// across every workflow, and keep .github/actions/setup-bazel a byte copy of
// beads' composite.

const (
	bazelMultiLaneWorkflow = ".github/workflows/bazel.yml"
	setupBazelDir          = ".github/actions/setup-bazel"
)

// setupBazelBeadsDigests: sha256 of beads' .github/actions/setup-bazel files
// (beads main b8a9545c, #7174: R4's -Xmx4g client heap; action.yml from beads
// main 533f9529, #7379: MODULE.bazel in the runner cache key, and beads #7816:
// Bazelisk and Bazel from a runner-cache entry checked against their pins,
// whose steps it carries byte for byte). A change here is a change in beads
// first: copy the files from beads and update these digests in the same PR.
var setupBazelBeadsDigests = map[string]string{
	"action.yml":         "456616344388afaf3da244efe2fcd8930325684d0ceb86c3eff44616e99e14ba",
	"fork-credential.sh": "abd68bbacb42fa5c7a71d06aa652bcf0f2fbe870f00b13b51650fe95c3bef59e",
	"write-bazelrc.sh":   "ffd2f3ebca5a449e12db342c143b9d082cd1d3d5ab7abc8fac84475d5ed56550",
}

func TestSetupBazelIsBeadsByteCopy(t *testing.T) {
	root := repoRoot(t)
	for name, want := range setupBazelBeadsDigests {
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(readFile(t, root, setupBazelDir+"/"+name))))
		if got != want {
			t.Errorf("%s/%s sha256 %s, want %s (beads' copy): change beads' composite first, then copy it here", setupBazelDir, name, got, want)
		}
	}
}

// The composite is beads', but .bazelversion is gascity's: setup-bazel must
// pin a sha256 for this repository's Bazel on both architectures, or every
// lane fails at "Install Bazelisk" (ported from beads'
// TestBazelRestoredCachesAreVerified).
func TestSetupBazelPinsThisBazelVersion(t *testing.T) {
	root := repoRoot(t)
	version := strings.TrimSpace(readFile(t, root, ".bazelversion"))
	var action struct {
		Runs struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, root, setupBazelDir+"/action.yml")), &action); err != nil {
		t.Fatalf("parse %s/action.yml: %v", setupBazelDir, err)
	}
	install := ""
	for _, step := range action.Runs.Steps {
		if step.Name == "Install Bazelisk" {
			install = step.Run
		}
	}
	if install == "" {
		t.Fatalf("%s/action.yml has no Install Bazelisk step", setupBazelDir)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		pin := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(version+"/"+arch) + `\) bazel_sha=[0-9a-f]{64} ;;$`)
		if !pin.MatchString(install) {
			t.Errorf("setup-bazel pins no sha256 for Bazel %s (.bazelversion) on %s; add it in beads' composite and copy it here", version, arch)
		}
	}
	for _, want := range []string{
		`echo "BAZELISK_HOME=$RUNNER_TEMP/bazelisk-home"`,
		`echo "BAZELISK_VERIFY_SHA256=$bazel_sha"`,
		`echo "BAZEL_CI_BAZEL_SHA256=$bazel_sha"`,
		`bazel_version="$(tr -d '[:space:]' < .bazelversion)"`,
	} {
		if !strings.Contains(install, want) {
			t.Errorf("setup-bazel Install Bazelisk lacks %q", want)
		}
	}
	if strings.Contains(install, "bazel-ci-cache") {
		t.Errorf("setup-bazel puts Bazelisk's home in the runner cache; the Bazel binary must never be restored from it")
	}
}

// setup-bazel restores Bazelisk and the Bazel binary from a runner-cache
// entry of their own and checks both against their pins before running them
// (beads' TestSetupBazelBinariesComeFromAVerifiedCacheEntry pins the steps
// this copy carries). The composite saves nothing: the lane job's unit lane
// writes the entry, beside the runner cache, on a push to main that missed
// it, under the key setup-bazel restored.
func TestSetupBazelBinariesSavedFromTheUnitLane(t *testing.T) {
	steps := readCompositeSteps(t, setupBazelDir)
	restore := stepByID(steps, "bin-restore")
	if restore == nil || !strings.HasPrefix(restore.Uses, "actions/cache/restore@") || restore.With["path"] != "${{ runner.temp }}/bazel-bin" {
		t.Fatalf("%s has no bin-restore step restoring ${{ runner.temp }}/bazel-bin: %+v", setupBazelDir, restore)
	}
	for _, step := range steps {
		if strings.HasPrefix(step.Uses, "actions/cache/save@") {
			t.Errorf("%s step %q saves a cache; only the lane job's push-to-main steps do", setupBazelDir, step.Name)
		}
	}
	var save *multiLaneStep
	lane := readMultiLaneWorkflow(t).Jobs["lane"].Steps
	for i := range lane {
		if lane[i].Name == "Save Bazelisk and Bazel" {
			save = &lane[i]
		}
	}
	if save == nil {
		t.Fatalf("%s lane job has no Save Bazelisk and Bazel step", bazelMultiLaneWorkflow)
	}
	if !strings.HasPrefix(save.Uses, "actions/cache/save@") || save.With["path"] != restore.With["path"] ||
		save.With["key"] != "${{ steps.bazel.outputs.bin-cache-key }}" {
		t.Errorf("lane job: Save Bazelisk and Bazel uses %q with %v; want actions/cache/save of %s under setup-bazel's bin-cache-key", save.Uses, save.With, restore.With["path"])
	}
	if want := runnerCacheSaveScope + "steps.bazel.outcome == 'success' && steps.bazel.outputs.bin-cache-hit != 'true'"; save.If != want {
		t.Errorf("lane job: Save Bazelisk and Bazel if %q, want %q (the unit lane, on a push to main that missed)", save.If, want)
	}
}

// bazelRCFlagValue returns the value of the last .bazelrc line "<prefix>=<value>"
// (e.g. prefix "test:ci --test_env=PATH"), or "".
func bazelRCFlagValue(rc, prefix string) string {
	m := regexp.MustCompile(`(?m)^`+regexp.QuoteMeta(prefix)+`=(\S+)\s*$`).FindAllStringSubmatch(rc, -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1][1]
}

// bazel.yml's lanes, pre-push and developers share remote cache entries
// only if their actions hash alike. The test PATH and every other key input
// are committed unconditionally in .bazelrc, and --config=ci carries no key
// input (bazel_key_parity_test.go checks both); this test pins the rest: the
// tagged-suite configs carry the suites' flags, and the remote modes give
// 2 vCPU clients minimal downloads and 64 actions in flight.
func TestBazelCIConfigSuiteConfigs(t *testing.T) {
	rc := readFile(t, repoRoot(t), ".bazelrc")

	if bazelRCFlagValue(rc, "test --test_env=PATH") == "" {
		t.Errorf(".bazelrc pins no unconditional test PATH (test --test_env=PATH=...)")
	}
	for _, config := range []string{"remote-exec", "fork-cache"} {
		for _, flag := range []string{"--remote_download_minimal", "--jobs=64"} {
			if !strings.Contains(rc, "\nbuild:"+config+" "+flag+"\n") {
				t.Errorf(".bazelrc lacks build:%s %s", config, flag)
			}
		}
	}
	for config, flags := range map[string]string{
		"acceptance":  "--define=gotags=acceptance_a --test_timeout=1100",
		"integration": "--define=gotags=integration --test_timeout=1100",
	} {
		for _, f := range strings.Fields(flags) {
			if !strings.Contains(rc, "\ntest:"+config+" "+f+"\n") {
				t.Errorf(".bazelrc lacks test:%s %s", config, f)
			}
		}
	}
	for _, line := range []string{
		"test:ci --flaky_test_attempts=1",
		"test:ci --experimental_remote_cache_eviction_retries=0",
		// Tests run beside nogo, not after it (bazel_key_parity_test.go
		// classifies the flag non-key).
		"test:ci --experimental_use_validation_aspect",
	} {
		if !strings.Contains(rc, "\n"+line+"\n") {
			t.Errorf(".bazelrc lacks %q", line)
		}
	}
	// Every PR and push lane reuses cached results; only test:fresh (the
	// nightly fresh-test-results run, bazel-nightly.yml) may force
	// re-execution.
	sawFresh := false
	for _, o := range parseBazelRC(rc) {
		if o.flag != "--nocache_test_results" {
			continue
		}
		if o.command == "test" && o.config == "fresh" {
			sawFresh = true
			continue
		}
		t.Errorf(".bazelrc sets --nocache_test_results on %s:%s; only test:fresh may force re-execution, so every other lane reuses cached results", o.command, o.config)
	}
	if !sawFresh {
		t.Errorf(".bazelrc has no test:fresh --nocache_test_results (the nightly fresh run's config)")
	}
}

type multiLaneStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
	// A string: some steps set it from an expression.
	ContinueOnError string `yaml:"continue-on-error"`
	TimeoutMinutes  int    `yaml:"timeout-minutes"`
}

type multiLaneJob struct {
	Name        string            `yaml:"name"`
	If          string            `yaml:"if"`
	Needs       any               `yaml:"needs"`
	RunsOn      string            `yaml:"runs-on"`
	Permissions map[string]string `yaml:"permissions"`
	Outputs     map[string]string `yaml:"outputs"`
	Env         map[string]string `yaml:"env"`
	// A string: some jobs set it from an expression.
	ContinueOnError string `yaml:"continue-on-error"`
	Strategy        struct {
		FailFast *bool          `yaml:"fail-fast"`
		Matrix   map[string]any `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []multiLaneStep `yaml:"steps"`
}

type multiLaneWorkflow struct {
	On          map[string]yaml.Node `yaml:"on"`
	Concurrency map[string]string    `yaml:"concurrency"`
	Permissions map[string]string    `yaml:"permissions"`
	Jobs        map[string]multiLaneJob
}

// gascityRequiredChecks: the required check names of main's classic branch
// protection. They are a subset of ciUnionRequiredChecks
// (ci_required_checks_union_test.go), which adds the storeclass gate that
// ruleset 14017226 requires. Two jobs with one of these names would let
// either satisfy it.
var gascityRequiredChecks = []string{
	"Check",
	"Analyze (actions)",
	"Analyze (go)",
	"Analyze (javascript-typescript)",
	"Analyze (python)",
	"CI / required",
	"bazel test (side-by-side)",
	"BUILD files in sync",
}

// Each lane's exact bazel command. Every lane passes --config=ci and reuses
// cached test results; there is no --config=sole-run.
var multiLaneCommands = map[string]string{
	"unit":                 "test --config=ci --keep_going //...",
	"acceptance":           "test --config=ci --config=acceptance --keep_going //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests",
	"integration":          "test --config=ci --config=integration --keep_going //test/integration:integration_test",
	"integration-packages": "test --config=ci --config=integration-packages --keep_going //test:integration_packages",
	"integration-smoke":    "test --config=ci --config=integration --keep_going //test/integration:integration_smoke_test",
	"split-strict":         "test --config=ci --keep_going //cmd/gc:gc_split_strict_test //internal/api:api_split_strict_test",
	// The timer-bound tests at their real timers (test/acceptance/BUILD.bazel
	// REALTIME_TESTS, test/conversationlane/BUILD.bazel REALTIME_TWINS):
	// nightly, dispatches (RC Gate included) and fresh runs only.
	"acceptance-realtime":           "test --config=ci --config=acceptance --keep_going //test/acceptance:acceptance_realtime_tests",
	"integration-packages-realtime": "test --config=ci --config=integration-packages --keep_going //test/conversationlane:conversationlane_realtime_tests",
}

// multiLaneRealtimeLanes: the lanes that run the timer-bound tests at their
// real timers. They start on the nightly schedule, on every dispatch (RC
// Gate's included) and on every fresh run, in every mode, and never on a
// pull request, merge group or push: those run the same tests (shortened,
// where a target shortens them) in their own lanes.
var multiLaneRealtimeLanes = []string{"acceptance-realtime", "integration-packages-realtime"}

// multiLaneEvidenceOnly are the lanes whose failure never fails the run:
// integration until G3. The split-strict projection gate gates (ga-ylpbsy.94).
var multiLaneEvidenceOnly = map[string]bool{"integration": true}

const (
	// The lane job starts only for a non-empty lane list (an empty matrix is
	// an error) and takes its matrix from it whole.
	multiLaneIf      = "needs.rbe.outputs.lanes != '[]'"
	multiLaneInclude = "${{ fromJSON(needs.rbe.outputs.lanes) }}"
	// The concurrency group's literal prefix (never github.workflow, which
	// under workflow_call is the caller's name).
	multiLaneConcurrencyPrefix = "bazel-yml-"
	// The heap report warns above 3.5 GB of the 4 GB client heap (R4).
	multiLaneHeapWarn = `if [ -n "$peak" ] && [ "$peak" -gt 3584 ]; then`
)

func readMultiLaneWorkflow(t *testing.T) multiLaneWorkflow {
	t.Helper()
	var wf multiLaneWorkflow
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), bazelMultiLaneWorkflow)), &wf); err != nil {
		t.Fatalf("parse %s: %v", bazelMultiLaneWorkflow, err)
	}
	return wf
}

func TestBazelMultiLaneWorkflowTriggersAndPermissions(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	// pull_request (never pull_request_target: fork code must not run with
	// the base repository's token or secrets), merge groups (the merge
	// queue, scripts/ci_merge_queue_test.go), pushes to main, dispatches
	// and calls.
	on := slices.Sorted(maps.Keys(wf.On))
	if want := []string{"merge_group", "pull_request", "push", "workflow_call", "workflow_dispatch"}; !reflect.DeepEqual(on, want) {
		t.Errorf("%s on: %v, want exactly %v", bazelMultiLaneWorkflow, on, want)
	}
	// A PR's runs share a group and cancel each other; a merge group keys on
	// its own queue ref and is never canceled; every other event has a
	// group of its own (the run id): a push to main is never canceled, nor
	// replaced while pending by the next push. The prefix is a literal
	// (under workflow_call github.workflow is the caller's name).
	wantConcurrency := map[string]string{
		"group":              multiLaneConcurrencyPrefix + "${{ github.event_name == 'pull_request' && github.event.pull_request.number || github.event_name == 'merge_group' && github.ref || github.run_id }}",
		"cancel-in-progress": "${{ github.event_name == 'pull_request' }}",
	}
	if !reflect.DeepEqual(wf.Concurrency, wantConcurrency) {
		t.Errorf("concurrency = %v, want %v", wf.Concurrency, wantConcurrency)
	}
	readOnly := map[string]string{"contents": "read"}
	if !reflect.DeepEqual(wf.Permissions, readOnly) {
		t.Errorf("top-level permissions = %v, want %v", wf.Permissions, readOnly)
	}
	wantJobs := map[string]map[string]string{
		"rbe": {"contents": "read", "actions": "write", "pull-requests": "read"}, // dispatches rbe-worker-pool.yml; lists a PR's files (split-strict)
		// The worker-env preflight lists drift issues (tools/rbe/worker-env-drift).
		"lane":        {"contents": "read", "issues": "read"},
		"coverage":    {"contents": "read", "issues": "read"},
		"sync-check":  readOnly,
		"bep-summary": readOnly, // downloads this run's artifacts with the job token
		// rbe-worker S3a: secret-free (rbe-worker-repo-design.md §5.4, §6.3);
		// issues: read for the same worker-env preflight the lane job runs.
		"worker-host": {"contents": "read", "issues": "read"},
		"rrc-seed":    {"contents": "read", "id-token": "write"}, // the rbe-rrc-writer certificate (bazel_rrc_test.go)
		"rrc-verify":  {"contents": "read", "issues": "write"},   // the rrc-verify alert issue (bazel_rrc_test.go)
		// The nightly split-strict alert: this run's jobs, and its issue.
		"split-strict-alert": {"actions": "read", "issues": "write"},
		// The nightly realtime alert: the same two (ci_merge_queue_test.go).
		"realtime-alert": {"actions": "read", "issues": "write"},
		"gate":           nil, // the top-level contents: read
	}
	if len(wf.Jobs) != len(wantJobs) {
		t.Errorf("%s has %d jobs, want %d (%v)", bazelMultiLaneWorkflow, len(wf.Jobs), len(wantJobs), wantJobs)
	}
	for id, want := range wantJobs {
		job, ok := wf.Jobs[id]
		if !ok {
			t.Errorf("%s has no %s job", bazelMultiLaneWorkflow, id)
			continue
		}
		if !reflect.DeepEqual(job.Permissions, want) {
			t.Errorf("job %s permissions = %v, want %v", id, job.Permissions, want)
		}
	}
}

// multiLaneRBEStep returns the rbe job's step with id.
func multiLaneRBEStep(t *testing.T, wf multiLaneWorkflow, id string) multiLaneStep {
	t.Helper()
	for _, step := range wf.Jobs["rbe"].Steps {
		if step.ID == id {
			return step
		}
	}
	t.Fatalf("%s: the rbe job has no step %q", bazelMultiLaneWorkflow, id)
	return multiLaneStep{}
}

// readStepOutput returns the value of name in a $GITHUB_OUTPUT file, and
// whether it is there.
func readStepOutput(t *testing.T, path, name string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	value, found := "", false
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, name+"="); ok {
			value, found = v, true
		}
	}
	return value, found
}

// multiLaneLanes runs the rbe job's Lanes step for an event, a mode and
// fresh-test-results ("true" or "false") and returns its raw lanes output
// (the string the lane job's if compares).
func multiLaneLanes(t *testing.T, script, event, mode, fresh string, splitPaths ...string) (string, error) {
	t.Helper()
	paths := ""
	if len(splitPaths) > 0 {
		paths = splitPaths[0]
	}
	lanes, _, out, err := multiLaneLanesFull(t, script, event, mode, fresh, paths)
	if err != nil {
		return out, err
	}
	return lanes, nil
}

// multiLaneLanesFull: multiLaneLanes, plus the step summary and the step's
// combined output (where a ::notice goes).
func multiLaneLanesFull(t *testing.T, script, event, mode, fresh, splitPaths string) (lanes, summary, out string, err error) {
	t.Helper()
	dir := t.TempDir()
	output := filepath.Join(dir, "output")
	summaryPath := filepath.Join(dir, "summary")
	out, err = runWorkflowStepScript(t, dir, script, map[string]string{
		"EVENT":               event,
		"MODE":                mode,
		"FRESH":               fresh,
		"SPLIT_STRICT_PATHS":  splitPaths,
		"GITHUB_OUTPUT":       output,
		"GITHUB_STEP_SUMMARY": summaryPath,
	})
	if err != nil {
		return "", "", out, err
	}
	lanes, ok := readStepOutput(t, output, "lanes")
	if !ok {
		t.Fatalf("Lanes step (event %s, mode %s, fresh %s) wrote no lanes output:\n%s", event, mode, fresh, out)
	}
	s, err := os.ReadFile(summaryPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return lanes, string(s), out, nil
}

// multiLaneForkCertificates caps the rbe-fork certificates (one per lane) a
// fork run mints: well inside the mint's 12 per run and 160 per PR a day, so
// a run and a few re-runs never hit them.
const multiLaneForkCertificates = 4

var (
	multiLaneEvents = []string{"pull_request", "merge_group", "push", "workflow_dispatch", "workflow_call", "schedule"}
	multiLaneModes  = []string{"remote", "fork-ro", "fork-rw", "cache", "local"}
)

// wantMultiLanes: the lanes each (event, mode) starts, in order, for a pull
// request or merge group that does not touch the split-strict storage paths.
func wantMultiLanes(event, mode string) []string {
	return wantMultiLanesPaths(event, mode, "false", "false")
}

// wantMultiLanesPaths is wantMultiLanes with the Split-strict paths step's
// answer for a pull request or merge group ("" off every other event) and
// fresh-test-results ("true" or "false").
func wantMultiLanesPaths(event, mode, splitPaths, fresh string) []string {
	// Every mode tests (the gate fails a run with no lane). Acceptance and
	// the gating integration lanes run in every mode, the fork pool's
	// (fork-ro: no network) included: gc init no longer clones gascity-packs
	// (#7005), and no integration_packages target needs the network.
	lanes := []string{"unit", "acceptance", "integration-packages", "integration-smoke"}
	// Nightly (schedule, via bazel-nightly.yml) and dispatches only, until
	// G3; off every push (rbe-ci-cost-latency-study.md recommendation 5).
	if event == "workflow_dispatch" || event == "schedule" {
		lanes = append(lanes, "integration")
	}
	if multiLaneRealtimeStarts(event, fresh) {
		lanes = append(lanes, multiLaneRealtimeLanes...)
	}
	// The split-strict gate runs remotely only (no fork certificate, no
	// local re-execution of two whole suites): nightly, on dispatch, on pull
	// requests that touch the storage paths, and on merge groups whose entry
	// does (ga-splitstrict-mergegroup-stopgap). A merge group takes mode
	// remote whenever rbe-west is on (vars.RBE_WEST_WORKERS and the executor
	// secret).
	if mode == "remote" && (event == "schedule" || event == "workflow_dispatch" ||
		((event == "pull_request" || event == "merge_group") && splitPaths == "true")) {
		lanes = append(lanes, "split-strict")
	}
	return lanes
}

// TestBazelMultiLaneLaneList runs the rbe job's Lanes step for every event
// and mode and checks the lane job's matrix it yields: the lanes that start,
// each lane's exact command, evidence-only on integration only, and at most
// multiLaneForkCertificates lanes (one rbe-fork certificate each) for a fork
// PR.
func TestBazelMultiLaneLaneList(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	step := multiLaneRBEStep(t, wf, "lanes")
	wantEnv := map[string]string{
		"EVENT":              "${{ github.event_name }}",
		"MODE":               "${{ steps.decide.outputs.mode }}",
		"FRESH":              "${{ inputs.fresh-test-results }}",
		"SPLIT_STRICT_PATHS": "${{ steps.splitpaths.outputs.touched }}",
	}
	if step.If != "" || !reflect.DeepEqual(step.Env, wantEnv) {
		t.Errorf("Lanes step: if %q, env %v; want it unconditional with env %v", step.If, step.Env, wantEnv)
	}
	if got := wf.Jobs["rbe"].Outputs["lanes"]; got != "${{ steps.lanes.outputs.lanes }}" {
		t.Errorf("rbe job output lanes = %q, want the Lanes step's", got)
	}

	for _, event := range multiLaneEvents {
		for _, mode := range multiLaneModes {
			for _, fresh := range []string{"false", "true"} {
				for _, splitPaths := range []string{"false", "true"} {
					if splitPaths == "true" && event != "pull_request" && event != "merge_group" {
						continue
					}
					raw, summary, out, err := multiLaneLanesFull(t, step.Run, event, mode, fresh, splitPaths)
					if err != nil {
						t.Errorf("Lanes step (event %s, mode %s, fresh %s) failed: %v\n%s", event, mode, fresh, err, out)
						continue
					}
					// A pull request or merge group on the storage paths that
					// this mode cannot test says so, in a notice and the step
					// summary, instead of passing silently.
					wantNotRun := splitPaths == "true" && mode != "remote"
					if notice := strings.Contains(out, "::notice title=split-strict not run::"); notice != wantNotRun {
						t.Errorf("event %s, mode %s, fresh %s, paths %s: split-strict not-run notice %v, want %v\n%s", event, mode, fresh, splitPaths, notice, wantNotRun, out)
					}
					if said := strings.Contains(summary, "split-strict: not run (mode "+mode+")"); said != wantNotRun {
						t.Errorf("event %s, mode %s, fresh %s, paths %s: step summary says split-strict did not run: %v, want %v\n%s", event, mode, fresh, splitPaths, said, wantNotRun, summary)
					}
					want := wantMultiLanesPaths(event, mode, splitPaths, fresh)
					var entries []map[string]any
					if err := json.Unmarshal([]byte(raw), &entries); err != nil {
						t.Errorf("event %s, mode %s, fresh %s: lanes %q is not a JSON array of objects: %v", event, mode, fresh, raw, err)
						continue
					}
					got := []string{}
					for _, entry := range entries {
						name, _ := entry["lane"].(string)
						got = append(got, name)
						wantCmd := multiLaneCommands[name]
						if fresh == "true" {
							wantCmd += " --config=fresh"
						}
						if cmd, _ := entry["cmd"].(string); cmd != wantCmd {
							t.Errorf("event %s, mode %s, fresh %s: lane %s cmd %q, want %q", event, mode, fresh, name, cmd, wantCmd)
						}
						// Evidence-only (exit 0 on failure): integration until G3.
						ev, set := entry["evidence-only"]
						if multiLaneEvidenceOnly[name] != (set && ev == true) {
							t.Errorf("event %s, mode %s, fresh %s: lane %s evidence-only %v; want true on integration only", event, mode, fresh, name, ev)
						}
						for key := range entry {
							if key != "lane" && key != "cmd" && key != "evidence-only" {
								t.Errorf("event %s, mode %s, fresh %s: lane %s: unexpected matrix key %q", event, mode, fresh, name, key)
							}
						}
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("event %s, mode %s, fresh %s: lanes %v, want %v", event, mode, fresh, got, want)
					}
					// The decide step reaches a fork mode on pull_request runs only.
					if event == "pull_request" && strings.HasPrefix(mode, "fork-") && len(got) > multiLaneForkCertificates {
						t.Errorf("event %s, mode %s, fresh %s: %d lanes; a fork run mints at most %d rbe-fork certificates", event, mode, fresh, len(got), multiLaneForkCertificates)
					}
				}
			}
		}
	}
	// skip (rbe-west off) is gone: that is mode cache now, which tests.
	for _, mode := range []string{"bogus", "skip"} {
		if out, err := multiLaneLanes(t, step.Run, "pull_request", mode, "false"); err == nil {
			t.Errorf("Lanes step accepted mode %s: %s", mode, out)
		}
	}
}

// TestBazelRealtimeLanesStartOnScheduleDispatchOrFresh guards the
// real-timer coverage: the real-timer acceptance twins once ran only under
// fresh-test-results, which fresh-on-drift makes weekly and RC Gate (a
// dispatch that asks for no fresh results) never sets, so a release
// candidate ran no test at its real timers. The realtime lanes must start
// on the nightly schedule and on every dispatch whatever fresh says, in
// every mode, and gate (RC Gate blocks on them); never on a pull request or
// merge group, and on a push only when fresh is asked for, which a push
// never does.
func TestBazelRealtimeLanesStartOnScheduleDispatchOrFresh(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	step := multiLaneRBEStep(t, wf, "lanes")
	for _, event := range multiLaneEvents {
		for _, mode := range multiLaneModes {
			for _, fresh := range []string{"false", "true", ""} {
				raw, _, out, err := multiLaneLanesFull(t, step.Run, event, mode, fresh, "")
				if err != nil {
					t.Errorf("Lanes step (event %s, mode %s, fresh %q) failed: %v\n%s", event, mode, fresh, err, out)
					continue
				}
				var entries []map[string]any
				if err := json.Unmarshal([]byte(raw), &entries); err != nil {
					t.Fatalf("event %s, mode %s, fresh %q: lanes %q: %v", event, mode, fresh, raw, err)
				}
				started := map[string]map[string]any{}
				for _, e := range entries {
					started[fmt.Sprint(e["lane"])] = e
				}
				want := multiLaneRealtimeStarts(event, fresh)
				// Never fresh alone: the schedule and every dispatch start them
				// whatever fresh says.
				if (event == "schedule" || event == "workflow_dispatch") && !want {
					t.Fatalf("multiLaneRealtimeStarts(%s, %q) is false", event, fresh)
				}
				for _, lane := range multiLaneRealtimeLanes {
					e, ok := started[lane]
					if ok != want {
						t.Errorf("event %s, mode %s, fresh %q: realtime lane %s started %v, want %v (schedule, dispatch or fresh)", event, mode, fresh, lane, ok, want)
						continue
					}
					if ok && e["evidence-only"] != nil {
						t.Errorf("event %s, mode %s, fresh %q: realtime lane %s is evidence-only; it gates, so a red one fails RC Gate", event, mode, fresh, lane)
					}
				}
				// The acceptance lane no longer carries the real-timer twins:
				// they run once, in acceptance-realtime.
				if cmd := fmt.Sprint(started["acceptance"]["cmd"]); strings.Contains(cmd, "realtime") {
					t.Errorf("event %s, mode %s, fresh %q: the acceptance lane runs %q; the real-timer twins belong to acceptance-realtime alone", event, mode, fresh, cmd)
				}
			}
		}
	}
	for lane, suite := range map[string]string{
		"acceptance-realtime":           "//test/acceptance:acceptance_realtime_tests",
		"integration-packages-realtime": "//test/conversationlane:conversationlane_realtime_tests",
	} {
		if !strings.HasSuffix(multiLaneCommands[lane], " "+suite) {
			t.Errorf("lane %s runs %q, want it to end in %s", lane, multiLaneCommands[lane], suite)
		}
	}
}

// multiLaneRealtimeStarts: whether the real-timer lanes start, in every
// mode: on the nightly schedule, on every dispatch (RC Gate's included) and
// on a fresh run, but never on a pull request or merge group, even one that
// claimed fresh results (none can: fresh-test-results is a dispatch and call
// input), so a fork run still mints at most multiLaneForkCertificates.
func multiLaneRealtimeStarts(event, fresh string) bool {
	switch event {
	case "schedule", "workflow_dispatch":
		return true
	case "pull_request", "merge_group":
		return false
	}
	return fresh == "true"
}

// multiLaneLaneNames: every lane any (event, mode) starts.
func multiLaneLaneNames() []string {
	var names []string
	for _, event := range multiLaneEvents {
		for _, mode := range multiLaneModes {
			for _, lane := range wantMultiLanes(event, mode) {
				if !slices.Contains(names, lane) {
					names = append(names, lane)
				}
			}
		}
	}
	return names
}

func TestBazelMultiLaneWorkflowShape(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	lane, ok := wf.Jobs["lane"]
	if !ok {
		t.Fatalf("%s has no lane job", bazelMultiLaneWorkflow)
	}

	if want := "bazel / ${{ matrix.lane }}"; lane.Name != want {
		t.Errorf("lane job name = %q, want %q", lane.Name, want)
	}

	// The matrix is the rbe job's lane list, whole (TestBazelMultiLaneLaneList
	// runs it); the job is skipped where the list is empty.
	if lane.If != multiLaneIf {
		t.Errorf("lane if = %q, want %q", lane.If, multiLaneIf)
	}
	if want := map[string]any{"include": multiLaneInclude}; !reflect.DeepEqual(lane.Strategy.Matrix, want) {
		t.Errorf("lane matrix = %v, want %v (an exclude cannot drop a lane an include entry names)", lane.Strategy.Matrix, want)
	}
	if lane.Strategy.FailFast == nil || *lane.Strategy.FailFast {
		t.Errorf("lane strategy: want fail-fast: false")
	}
	// Unit and acceptance run on 8 vCPU, every other lane on 4: a remote
	// lane's client-side loading and analysis is CPU-bound (ga-vnycm2.8:
	// 23-34 s on 4 vCPU, 15-19 s on 8), and every other mode executes here,
	// or may (a fork lane's fallback to the read-only cache). A fork
	// repository's own CI has no Blacksmith: ubuntu-latest
	// (TestBazelForkRepositoryFromEventContext).
	if want := "${{ github.repository_owner_id != '" + gastownhallOwnerID + "' && 'ubuntu-latest' || (matrix.lane == 'unit' || matrix.lane == 'acceptance') && 'blacksmith-8vcpu-ubuntu-2404' || 'blacksmith-4vcpu-ubuntu-2404' }}"; lane.RunsOn != want {
		t.Errorf("lane runs-on = %q, want %q", lane.RunsOn, want)
	}

	// Every checkout is full blobless history, then fresh-merge onto the rbe
	// job's base-sha, so every lane tests one tree.
	for _, id := range []string{"lane", "sync-check"} {
		steps := wf.Jobs[id].Steps
		if len(steps) < 2 || !strings.HasPrefix(steps[0].Uses, "actions/checkout@") ||
			steps[0].With["fetch-depth"] != "0" || steps[0].With["filter"] != "blob:none" ||
			steps[1].Uses != freshMergeUses ||
			!reflect.DeepEqual(steps[1].With, map[string]string{"base-sha": "${{ needs.rbe.outputs.base-sha }}"}) {
			t.Errorf("job %s: first steps must be a full-history blobless checkout, then %s with the rbe job's base-sha", id, freshMergeUses)
		}
	}

	var tmpdir bool
	var testStep *multiLaneStep
	for i, step := range lane.Steps {
		tmpdir = tmpdir || strings.Contains(step.Run, "mkdir -p /tmp/bt")
		if step.ID == "test" {
			testStep = &lane.Steps[i]
		}
	}
	if !tmpdir {
		t.Error("lane job: no /tmp/bt step")
	}
	if testStep == nil || testStep.Env["CMD"] != "${{ matrix.cmd }}" || testStep.Env["EVIDENCE_ONLY"] != "${{ matrix.evidence-only == true }}" ||
		!strings.Contains(testStep.Run, `read -r -a args <<<"$CMD"`) {
		t.Errorf("lane job: the test step must run matrix.cmd as words and read matrix.evidence-only")
	}
	for _, id := range []string{"lane", "coverage"} {
		heap := false
		for _, step := range wf.Jobs[id].Steps {
			if step.Name == "Bazel client heap" && strings.Contains(step.Run, "bazel info peak-heap-size") &&
				strings.Contains(step.Run, multiLaneHeapWarn) && strings.Contains(step.Run, "::warning ") {
				heap = true
			}
		}
		if !heap {
			t.Errorf("job %s: no Bazel client heap step that warns above 3.5 GB (%s)", id, multiLaneHeapWarn)
		}
	}
}

// multiLaneGateEvaluate returns the gate job's Evaluate script, after
// checking it runs always() over rbe, lane, sync-check and worker-host (S3a)
// with the env the cases below set.
func multiLaneGateEvaluate(t *testing.T, wf multiLaneWorkflow) string {
	t.Helper()
	gate := wf.Jobs["gate"]
	if gate.If != "always()" || !reflect.DeepEqual(gate.Needs, []any{"rbe", "lane", "sync-check", "worker-host"}) {
		t.Errorf("gate: if %q, needs %v; want always() over rbe, lane, sync-check, worker-host", gate.If, gate.Needs)
	}
	for _, step := range gate.Steps {
		if step.Name != "Evaluate" {
			continue
		}
		for k, v := range map[string]string{
			"LANE_LIST":   "${{ needs.rbe.outputs.lanes }}",
			"RBE":         "${{ needs.rbe.result }}",
			"LANES":       "${{ needs.lane.result }}",
			"SYNC":        "${{ needs.sync-check.result }}",
			"WORKER_HOST": "${{ needs.worker-host.result }}",
		} {
			if step.Env[k] != v {
				t.Errorf("gate Evaluate env %s = %q, want %q", k, step.Env[k], v)
			}
		}
		return step.Run
	}
	t.Fatalf("%s: the gate job has no Evaluate step", bazelMultiLaneWorkflow)
	return ""
}

// multiLaneGatePasses runs the gate's Evaluate script for an event and mode
// with job results and the rbe job's lane list.
func multiLaneGatePasses(t *testing.T, script, event, mode, laneList, rbe, lanes, sync, workerHost string) bool {
	t.Helper()
	_, err := runWorkflowStepScript(t, t.TempDir(), script, map[string]string{
		"EVENT": event, "MODE": mode,
		"LANE_LIST": laneList, "RBE": rbe, "LANES": lanes, "SYNC": sync, "WORKER_HOST": workerHost,
	})
	return err == nil
}

// TestBazelMultiLaneGate runs the gate: rbe, sync-check and the lanes must
// all succeed; skipped lanes (an empty lane list) or a missing lane list fail
// it whatever the event.
func TestBazelMultiLaneGate(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	script := multiLaneGateEvaluate(t, wf)
	someLanes := `[{"lane":"unit","cmd":"test --config=ci --keep_going //..."}]`
	for _, c := range []struct {
		event, mode, laneList, rbe, lanes, sync, workerHost string
		pass                                                bool
	}{
		{"pull_request", "remote", someLanes, "success", "success", "success", "success", true},
		{"pull_request", "cache", someLanes, "success", "success", "success", "success", true},
		{"push", "remote", someLanes, "success", "success", "success", "success", true},
		{"pull_request", "remote", someLanes, "success", "failure", "success", "success", false},
		{"pull_request", "remote", someLanes, "success", "cancelled", "success", "success", false}, //nolint:misspell // GitHub Actions job result value
		{"pull_request", "remote", someLanes, "success", "skipped", "success", "success", false},
		{"pull_request", "remote", someLanes, "success", "success", "failure", "success", false},
		{"pull_request", "remote", someLanes, "success", "success", "skipped", "success", false},
		{"pull_request", "remote", someLanes, "failure", "success", "success", "success", false},
		{"pull_request", "remote", someLanes, "success", "success", "success", "failure", false},
		{"pull_request", "remote", someLanes, "success", "success", "success", "skipped", false},
		{"pull_request", "cache", "[]", "success", "skipped", "success", "success", false},
		{"push", "cache", "[]", "success", "skipped", "success", "success", false},
		{"workflow_dispatch", "cache", "[]", "success", "skipped", "success", "success", false},
		{"pull_request", "remote", "", "failure", "skipped", "success", "success", false},
		{"pull_request", "remote", "", "success", "skipped", "success", "success", false},
		{"push", "remote", "", "success", "success", "success", "success", false},
	} {
		if got := multiLaneGatePasses(t, script, c.event, c.mode, c.laneList, c.rbe, c.lanes, c.sync, c.workerHost); got != c.pass {
			t.Errorf("gate (event %s, mode %s) with lane list %q, rbe %s, lanes %s, sync %s, worker-host %s: pass %v, want %v",
				c.event, c.mode, c.laneList, c.rbe, c.lanes, c.sync, c.workerHost, got, c.pass)
		}
	}
}

// requiredCheckJobs maps each required check name to the jobs, across every
// workflow, whose name renders to it (matrix names expanded over the lanes).
func requiredCheckJobs(t *testing.T) map[string][]string {
	t.Helper()
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	for _, f := range files {
		var wf struct {
			Jobs map[string]struct {
				Name string `yaml:"name"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal([]byte(readFile(t, root, filepath.Join(".github", "workflows", filepath.Base(f)))), &wf); err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for id, job := range wf.Jobs {
			names := []string{job.Name}
			if job.Name == "" {
				names = []string{id} // GitHub names an unnamed job by its id
			}
			if strings.Contains(job.Name, "${{ matrix.lane }}") {
				names = nil
				for _, l := range multiLaneLaneNames() {
					names = append(names, strings.ReplaceAll(job.Name, "${{ matrix.lane }}", l))
				}
			}
			for _, name := range names {
				for _, required := range gascityRequiredChecks {
					if strings.EqualFold(strings.TrimSpace(name), required) {
						found[required] = append(found[required], filepath.Base(f)+":"+id)
					}
				}
			}
		}
	}
	return found
}

// TestBazelMultiLaneGateUnderRequiredNameRunsLanes: the required Bazel checks
// are bazel.yml's, each on exactly one job of all workflows (two jobs of one
// name would let either satisfy it): "bazel test (side-by-side)" is the gate,
// which fans in rbe, every lane and sync-check, and "BUILD files in sync" is
// sync-check. For every event and mode the rbe job starts unit and
// acceptance, and the gate passes only when those lanes ran and succeeded.
func TestBazelMultiLaneGateUnderRequiredNameRunsLanes(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	found := requiredCheckJobs(t)
	for name, want := range map[string]string{
		"bazel test (side-by-side)": "bazel.yml:gate",
		"BUILD files in sync":       "bazel.yml:sync-check",
	} {
		if !reflect.DeepEqual(found[name], []string{want}) {
			t.Errorf("required check %q is produced by %v, want exactly %s", name, found[name], want)
		}
	}
	if got := wf.Jobs["gate"].Name; got != "bazel test (side-by-side)" {
		t.Errorf("gate job name %q", got)
	}
	if got := wf.Jobs["sync-check"].Name; got != "BUILD files in sync" {
		t.Errorf("sync-check job name %q", got)
	}
	// Only the gate and sync-check of bazel.yml carry a required name.
	for id, job := range wf.Jobs {
		if id == "gate" || id == "sync-check" {
			continue
		}
		for _, required := range gascityRequiredChecks {
			if strings.EqualFold(strings.TrimSpace(job.Name), required) {
				t.Errorf("bazel.yml job %s is named %q, a required check", id, job.Name)
			}
		}
	}
	// sync-check runs whenever the gate does (it never sits behind a lane).
	if sync := wf.Jobs["sync-check"]; sync.If != "" || !reflect.DeepEqual(sync.Needs, "rbe") {
		t.Errorf("sync-check: if %q, needs %v; want unconditional, needing rbe alone (for base-sha)", sync.If, sync.Needs)
	}

	script := multiLaneGateEvaluate(t, wf)
	lanesStep := multiLaneRBEStep(t, wf, "lanes")
	for _, event := range multiLaneEvents {
		for _, mode := range multiLaneModes {
			raw, err := multiLaneLanes(t, lanesStep.Run, event, mode, "false")
			if err != nil {
				t.Fatalf("Lanes step (event %s, mode %s) failed: %v\n%s", event, mode, err, raw)
			}
			var entries []map[string]any
			if err := json.Unmarshal([]byte(raw), &entries); err != nil {
				t.Fatalf("event %s, mode %s: lanes %q: %v", event, mode, raw, err)
			}
			var lanes []string
			for _, e := range entries {
				lanes = append(lanes, fmt.Sprint(e["lane"]))
			}
			if !slices.Contains(lanes, "unit") || !slices.Contains(lanes, "acceptance") {
				t.Errorf("event %s, mode %s: lanes %v; the required gate must fan in unit and acceptance", event, mode, lanes)
			}
			if !multiLaneGatePasses(t, script, event, mode, raw, "success", "success", "success", "success") {
				t.Errorf("event %s, mode %s: the gate fails though every job succeeded", event, mode)
			}
			for _, bad := range []string{"failure", "skipped", "cancelled"} { //nolint:misspell // GitHub Actions job result value
				if multiLaneGatePasses(t, script, event, mode, raw, "success", bad, "success", "success") {
					t.Errorf("event %s, mode %s: the gate passes with lanes %s", event, mode, bad)
				}
			}
			if multiLaneGatePasses(t, script, event, mode, "[]", "success", "skipped", "success", "success") {
				t.Errorf("event %s, mode %s: the gate passes a run with no lane", event, mode)
			}
			if multiLaneGatePasses(t, script, event, mode, raw, "success", "success", "success", "failure") {
				t.Errorf("event %s, mode %s: the gate passes though worker-host failed", event, mode)
			}
		}
	}
}

// TestBazelMultiLaneBaseSHA runs the rbe job's base-sha step against a stub
// git: exactly one head named refs/heads/<base_ref> (column 2, exact), three
// ls-remote attempts 5 s then 10 s apart, and no output otherwise.
func TestBazelMultiLaneBaseSHA(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	step := multiLaneRBEStep(t, wf, "base")
	if step.If != "github.event_name == 'pull_request'" || !reflect.DeepEqual(step.Env, map[string]string{"BASE_REF": "${{ github.base_ref }}"}) {
		t.Errorf("base step: if %q, env %v; want pull_request only, BASE_REF from github.base_ref", step.If, step.Env)
	}
	if got := wf.Jobs["rbe"].Outputs["base-sha"]; got != "${{ steps.base.outputs.base-sha }}" {
		t.Errorf("rbe job output base-sha = %q, want the base step's", got)
	}

	const (
		sha1 = "1111111111111111111111111111111111111111"
		sha2 = "2222222222222222222222222222222222222222"
	)
	for _, c := range []struct {
		name     string
		failures int    // ls-remote attempts that fail before it answers
		heads    string // its answer
		want     string // base-sha, "" for a failed step
		sleeps   string
	}{
		{"exact head", 0, sha1 + "\trefs/heads/main\n", sha1, ""},
		{"tail matches ignored", 0, sha2 + "\trefs/heads/x/refs/heads/main\n" + sha1 + "\trefs/heads/main\n", sha1, ""},
		{"third attempt", 2, sha1 + "\trefs/heads/main\n", sha1, "5\n10\n"},
		{"three failures", 3, sha1 + "\trefs/heads/main\n", "", "5\n10\n"},
		{"no head", 0, "", "", ""},
		{"tail match only", 0, sha2 + "\trefs/heads/x/refs/heads/main\n", "", ""},
		{"two heads", 0, sha1 + "\trefs/heads/main\n" + sha2 + "\trefs/heads/main\n", "", ""},
		{"not a sha", 0, "HEAD\trefs/heads/main\n", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			stubs := filepath.Join(dir, "stubs")
			if err := os.MkdirAll(stubs, 0o755); err != nil {
				t.Fatal(err)
			}
			heads := filepath.Join(dir, "heads")
			if err := os.WriteFile(heads, []byte(c.heads), 0o644); err != nil {
				t.Fatal(err)
			}
			calls, sleeps, output := filepath.Join(dir, "calls"), filepath.Join(dir, "sleeps"), filepath.Join(dir, "output")
			// git fails its first c.failures calls, then prints heads; every
			// call's arguments are logged.
			writeExecutable(t, filepath.Join(stubs, "git"), fmt.Sprintf(`#!/bin/sh
echo "$*" >> '%s'
n=$(wc -l < '%s')
[ "$n" -gt %d ] || exit 128
cat '%s'
`, calls, calls, c.failures, heads))
			writeExecutable(t, filepath.Join(stubs, "sleep"), "#!/bin/sh\necho \"$*\" >> '"+sleeps+"'\n")
			out, err := runWorkflowStepScript(t, dir, step.Run, map[string]string{
				"PATH":              stubs + ":" + os.Getenv("PATH"),
				"BASE_REF":          "main",
				"GITHUB_REPOSITORY": "gastownhall/gascity",
				"GITHUB_OUTPUT":     output,
			})
			got, written := readStepOutput(t, output, "base-sha")
			if c.want == "" {
				if err == nil || written {
					t.Errorf("step passed (base-sha %q, err %v); want it to fail with no output\n%s", got, err, out)
				}
			} else if err != nil || got != c.want {
				t.Errorf("base-sha %q (err %v), want %s\n%s", got, err, c.want, out)
			}
			if data, _ := os.ReadFile(sleeps); string(data) != c.sleeps {
				t.Errorf("slept %q, want %q", data, c.sleeps)
			}
			data, _ := os.ReadFile(calls)
			for _, call := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if want := "ls-remote --heads https://github.com/gastownhall/gascity refs/heads/main"; call != want {
					t.Errorf("git %q, want git %s", call, want)
				}
			}
		})
	}
}

// multiLaneDecide runs the rbe job's decide step with env (the mint stubbed
// by bazelTestCurlStub) and returns its mode and tier outputs.
func multiLaneDecide(t *testing.T, script string, env map[string]string) (mode, tier string, err error) {
	t.Helper()
	mode, tier, _, _, err = multiLaneDecideFull(t, script, env)
	return mode, tier, err
}

// multiLaneDecideFull: multiLaneDecide, plus the step summary and the curl
// stub's log (what was asked of the mint; empty when nothing was).
func multiLaneDecideFull(t *testing.T, script string, env map[string]string) (mode, tier, summary, curlLog string, err error) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "curl"), bazelTestCurlStub)
	output := filepath.Join(dir, "output")
	full := map[string]string{
		"PATH":                bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_OUTPUT":       output,
		"GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary"),
		"GITHUB_REPOSITORY":   "gastownhall/gascity",
		"GITHUB_RUN_ID":       "4242",
		"GITHUB_RUN_ATTEMPT":  "1",
		"BAZEL_TEST_CURL_LOG": filepath.Join(dir, "curl.log"),
		"RBE_VAR_ON":          "true",
		"RBE_INPUT_OFF":       "false",
		"RBE_INPUT_CACHE":     "false",
		"PULL_REQUEST":        "true",
		"FORK":                "false",
		"FORK_REPO":           "false",
		"DEPENDABOT":          "false",
		"HAS_EXECUTOR":        "true",
		"PR_NUMBER":           "6969",
	}
	maps.Copy(full, env)
	out, err := runWorkflowStepScript(t, dir, script, full)
	if err != nil {
		return "", "", "", "", fmt.Errorf("%w: %s", err, out)
	}
	mode, _ = readStepOutput(t, output, "mode")
	tier, _ = readStepOutput(t, output, "tier")
	if env["BAZEL_TEST_MINT"] != "" || env["FORK"] == "true" || env["DEPENDABOT"] == "true" {
		if b, _ := os.ReadFile(full["BAZEL_TEST_CURL_LOG"]); len(b) > 0 {
			if !strings.Contains(string(b), rbeForkStatusURL+"gascity&run=4242&attempt=1&pr=6969") ||
				!strings.HasPrefix(string(b), "-sS --connect-timeout 5 --max-time 30 ") {
				t.Errorf("decide asked the mint %q; want the status URL with --connect-timeout 5 --max-time 30", b)
			}
		}
	}
	s, _ := os.ReadFile(full["GITHUB_STEP_SUMMARY"])
	l, _ := os.ReadFile(full["BAZEL_TEST_CURL_LOG"])
	return mode, tier, string(s), string(l), nil
}

// TestBazelMultiLaneDecide runs the rbe job's decide step: fork and
// Dependabot pull requests ask rbe-west's mint, and only an open ro or rw
// answer yields a fork mode; anything else (closed, refused, unreachable,
// garbage, a tier that is neither) yields mode cache, whose lanes run here
// on the read-only cache, so such a PR is still tested. rbe-west off
// (vars.RBE_WEST_WORKERS) is mode cache too: no mode leaves a run untested.
func TestBazelMultiLaneDecide(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	step := multiLaneRBEStep(t, wf, "decide")
	for answer, want := range map[string]string{
		"ro": "fork-ro", "rw": "fork-rw", "closed": "cache", "rw-closed": "cache", "canary": "cache",
		"garbage": "cache", "evil": "cache", "unreachable": "cache",
	} {
		for _, who := range []string{"FORK", "DEPENDABOT"} {
			mode, tier, err := multiLaneDecide(t, step.Run, map[string]string{who: "true", "HAS_EXECUTOR": "false", "BAZEL_TEST_MINT": answer})
			if err != nil {
				t.Errorf("%s, mint %s: decide failed: %v", who, answer, err)
				continue
			}
			wantTier := strings.TrimPrefix(want, "fork-")
			if want == "cache" {
				wantTier = ""
			}
			if mode != want || tier != wantTier {
				t.Errorf("%s, mint %s: mode %q tier %q, want mode %q tier %q", who, answer, mode, tier, want, wantTier)
			}
		}
	}
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"same-repo PR":         {map[string]string{}, "remote"},
		"push":                 {map[string]string{"PULL_REQUEST": "false"}, "remote"},
		"rbe-west off":         {map[string]string{"RBE_VAR_ON": "false"}, "cache"},
		"rbe-west off, push":   {map[string]string{"RBE_VAR_ON": "false", "PULL_REQUEST": "false"}, "cache"},
		"no executor secret":   {map[string]string{"HAS_EXECUTOR": "false"}, "cache"},
		"rbe=cache dispatch":   {map[string]string{"PULL_REQUEST": "false", "RBE_INPUT_CACHE": "true"}, "cache"},
		"rbe=off dispatch":     {map[string]string{"PULL_REQUEST": "false", "RBE_INPUT_OFF": "true"}, "local"},
		"fork, rbe-west off":   {map[string]string{"FORK": "true", "RBE_VAR_ON": "false", "BAZEL_TEST_MINT": "ro"}, "fork-ro"},
		"fork, mint closed":    {map[string]string{"FORK": "true", "RBE_VAR_ON": "false", "BAZEL_TEST_MINT": "closed"}, "cache"},
		"rbe-west off, rbe=on": {map[string]string{"RBE_VAR_ON": "false", "HAS_EXECUTOR": "false"}, "cache"},
	} {
		mode, _, err := multiLaneDecide(t, step.Run, c.env)
		if err != nil {
			t.Errorf("%s: decide failed: %v", name, err)
			continue
		}
		if mode != c.want {
			t.Errorf("%s: mode %q, want %q", name, mode, c.want)
		}
		if !slices.Contains(multiLaneModes, mode) {
			t.Errorf("%s: mode %q is not one the Lanes step takes (%v)", name, mode, multiLaneModes)
		}
	}
	if _, _, err := multiLaneDecide(t, step.Run, map[string]string{"FORK": "true", "PR_NUMBER": "6969; rm -rf /"}); err == nil {
		t.Errorf("decide accepted a malformed PR number")
	}
	if _, _, err := multiLaneDecide(t, step.Run, map[string]string{"FORK_REPO": ""}); err == nil {
		t.Errorf("decide accepted an empty FORK_REPO")
	}
	if got := step.Env["FORK_REPO"]; got != multiLaneForkRepoValue {
		t.Errorf("decide env FORK_REPO = %q, want %q", got, multiLaneForkRepoValue)
	}

	// A fork repository's own CI (github.repository's owner is not
	// gastownhall: a push to the fork, a PR within it, a dispatch there) is
	// mode local whatever else holds: it never reads rbe-cache (mode cache)
	// and never asks the mint, and the summary says why. Fork PRs into
	// gascity run with github.repository gastownhall/gascity (FORK_REPO
	// false, the cases above).
	for name, env := range map[string]map[string]string{
		"PR within the fork":               {"FORK": "true", "HAS_EXECUTOR": "false", "BAZEL_TEST_MINT": "ro"},
		"PR within the fork, mint rw":      {"FORK": "true", "HAS_EXECUTOR": "false", "BAZEL_TEST_MINT": "rw"},
		"Dependabot PR within the fork":    {"DEPENDABOT": "true", "HAS_EXECUTOR": "false", "BAZEL_TEST_MINT": "ro"},
		"push, rbe-west var unset":         {"PULL_REQUEST": "false", "RBE_VAR_ON": "false", "HAS_EXECUTOR": "false"},
		"push, var and secret set somehow": {"PULL_REQUEST": "false"},
		"rbe=cache dispatch":               {"PULL_REQUEST": "false", "RBE_INPUT_CACHE": "true", "HAS_EXECUTOR": "false"},
		"rbe=off dispatch":                 {"PULL_REQUEST": "false", "RBE_INPUT_OFF": "true", "HAS_EXECUTOR": "false"},
		"same-repo-style PR, no secret":    {"HAS_EXECUTOR": "false"},
		"same-repo-style PR, rbe-west off": {"RBE_VAR_ON": "false", "HAS_EXECUTOR": "false"},
	} {
		env["FORK_REPO"] = "true"
		env["GITHUB_REPOSITORY"] = "someone/gascity"
		mode, tier, summary, curlLog, err := multiLaneDecideFull(t, step.Run, env)
		if err != nil {
			t.Errorf("fork repository, %s: decide failed: %v", name, err)
			continue
		}
		if mode != "local" || tier != "" {
			t.Errorf("fork repository, %s: mode %q tier %q, want local and no tier", name, mode, tier)
		}
		if curlLog != "" {
			t.Errorf("fork repository, %s: asked the mint: %q", name, curlLog)
		}
		if want := "Fork repository's own CI (someone/gascity): local, no rbe-cache"; !strings.Contains(summary, want) {
			t.Errorf("fork repository, %s: summary %q lacks %q", name, summary, want)
		}
	}
	// ...and outside one, the summary never says so.
	if _, _, summary, _, err := multiLaneDecideFull(t, step.Run, map[string]string{"HAS_EXECUTOR": "false"}); err != nil || strings.Contains(summary, "Fork repository's own CI") {
		t.Errorf("same-repo run: summary %q (err %v); want no fork-repository line", summary, err)
	}
}

// multiLaneForkRepoValue: the decide step's (and review-formulas.yml's mode
// step's) fork-repository test: true in a fork repository's own CI. It reads
// the owner's id, not its name, so renaming the org cannot turn upstream's
// own runs into fork runs.
const multiLaneForkRepoValue = "${{ github.repository_owner_id != '" + gastownhallOwnerID + "' }}"

// gastownhallOwnerID: the gastownhall org's account id (gh api
// orgs/gastownhall --jq .id), github.repository_owner_id in its runs.
const gastownhallOwnerID = "255961667"

// ghEventContext: a typed expression context for one run, as GitHub builds
// it: the github.* fields given, and the event payload (JSON, as the
// webhook delivers it) flattened under github.event. vars and secrets are
// whatever extra names (none for a fork pull_request run).
func ghEventContext(t *testing.T, github map[string]any, event string, extra map[string]any) map[string]any {
	t.Helper()
	var payload any
	if err := json.Unmarshal([]byte(event), &payload); err != nil {
		t.Fatalf("event payload: %v", err)
	}
	ctx := map[string]any{}
	var flatten func(prefix string, v any)
	flatten = func(prefix string, v any) {
		if m, ok := v.(map[string]any); ok {
			for k, sub := range m {
				flatten(prefix+"."+k, sub)
			}
			return
		}
		ctx[prefix] = v
	}
	flatten("github.event", payload)
	for k, v := range github {
		ctx["github."+k] = v
	}
	maps.Copy(ctx, extra)
	return ctx
}

// forkRepoEventCases: real event contexts for the fork-repository decision.
// A fork PR into gascity runs in gastownhall/gascity (FORK_REPO false, even
// though its head repo is a fork); a PR within a fork has a fork head too,
// but runs in the fork. upstream: the run's repository is gastownhall's.
var forkRepoEventCases = []struct {
	name     string
	upstream bool
	github   map[string]any
	event    string
	extra    map[string]any
	mode     string // bazel.yml decide (mint answering ro)
	rfMode   string // review-formulas.yml's mode step
}{
	{
		name: "fork PR into gastownhall/gascity", upstream: true,
		github: map[string]any{"event_name": "pull_request", "repository": "gastownhall/gascity", "repository_owner": "gastownhall", "repository_owner_id": gastownhallOwnerID, "actor": "someone", "ref": "refs/pull/6969/merge"},
		event:  `{"action": "synchronize", "number": 6969, "pull_request": {"number": 6969, "user": {"login": "someone"}, "head": {"ref": "fix", "repo": {"full_name": "someone/gascity", "fork": true}}, "base": {"ref": "main", "repo": {"full_name": "gastownhall/gascity", "fork": false}}}, "repository": {"full_name": "gastownhall/gascity", "fork": false, "default_branch": "main", "owner": {"login": "gastownhall", "id": 255961667}}}`,
		mode:   "fork-ro", rfMode: "cache",
	},
	{
		name: "same-repo PR in gastownhall/gascity", upstream: true,
		github: map[string]any{"event_name": "pull_request", "repository": "gastownhall/gascity", "repository_owner": "gastownhall", "repository_owner_id": gastownhallOwnerID, "actor": "maintainer", "ref": "refs/pull/6969/merge"},
		event:  `{"action": "opened", "number": 6969, "pull_request": {"number": 6969, "user": {"login": "maintainer"}, "head": {"ref": "fix", "repo": {"full_name": "gastownhall/gascity", "fork": false}}, "base": {"ref": "main", "repo": {"full_name": "gastownhall/gascity", "fork": false}}}, "repository": {"full_name": "gastownhall/gascity", "fork": false, "default_branch": "main", "owner": {"login": "gastownhall", "id": 255961667}}}`,
		extra:  map[string]any{"vars.RBE_WEST_WORKERS": "true", "secrets.RBE_WEST_EXECUTOR": "grpcs://executor.invalid"},
		mode:   "remote", rfMode: "remote",
	},
	{
		name: "push to main, org renamed (same id)", upstream: true,
		github: map[string]any{"event_name": "push", "repository": "gastowntown/gascity", "repository_owner": "gastowntown", "repository_owner_id": gastownhallOwnerID, "actor": "maintainer", "ref": "refs/heads/main"},
		event:  `{"ref": "refs/heads/main", "repository": {"full_name": "gastowntown/gascity", "fork": false, "default_branch": "main", "owner": {"login": "gastowntown", "id": 255961667}}}`,
		extra:  map[string]any{"vars.RBE_WEST_WORKERS": "true", "secrets.RBE_WEST_EXECUTOR": "grpcs://executor.invalid"},
		mode:   "remote", rfMode: "remote",
	},
	{
		name: "PR within a fork", upstream: false,
		github: map[string]any{"event_name": "pull_request", "repository": "someone/gascity", "repository_owner": "someone", "repository_owner_id": "31337", "actor": "someone", "ref": "refs/pull/12/merge"},
		event:  `{"action": "opened", "number": 6969, "pull_request": {"number": 6969, "user": {"login": "someone"}, "head": {"ref": "fix", "repo": {"full_name": "someone/gascity", "fork": true}}, "base": {"ref": "main", "repo": {"full_name": "someone/gascity", "fork": true}}}, "repository": {"full_name": "someone/gascity", "fork": true, "default_branch": "main", "owner": {"login": "someone", "id": 31337}}}`,
		mode:   "local", rfMode: "local",
	},
	{
		name: "push to a fork's main, a gastownhall-named owner", upstream: false,
		github: map[string]any{"event_name": "push", "repository": "gastownhall/gascity-fork", "repository_owner": "gastownhall", "repository_owner_id": "31337", "actor": "someone", "ref": "refs/heads/main"},
		event:  `{"ref": "refs/heads/main", "repository": {"full_name": "gastownhall/gascity-fork", "fork": true, "default_branch": "main", "owner": {"login": "gastownhall", "id": 31337}}}`,
		extra:  map[string]any{"vars.RBE_WEST_WORKERS": "true", "secrets.RBE_WEST_EXECUTOR": "grpcs://executor.invalid"},
		mode:   "local", rfMode: "local",
	},
}

// TestBazelForkRepositoryFromEventContext evaluates bazel.yml's decide step
// env, every bazel.yml job's runs-on and review-formulas.yml's mode step env
// on real event contexts (ghEventContext), then runs the steps: a fork PR
// into gastownhall/gascity keeps the fork modes (FORK_REPO false: the run's
// repository is gastownhall's), a fork repository's own CI is mode local
// whatever its owner's name, and gastownhall's own runs stay upstream after
// an org rename (the owner's id decides). Upstream, every job runs on
// Blacksmith; in a fork (no Blacksmith), every job that can run in mode
// local runs on ubuntu-latest, or it would queue for a day and never start.
func TestBazelForkRepositoryFromEventContext(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	decide := multiLaneRBEStep(t, wf, "decide")
	rf := readCriticalPathWorkflow(t, "review-formulas.yml")
	var rfMode *ciCriticalPathStep
	for i, s := range rf.Jobs["gate"].Steps {
		if s.ID == "mode" {
			rfMode = &rf.Jobs["gate"].Steps[i]
		}
	}
	if rfMode == nil {
		t.Fatal("review-formulas.yml gate job has no mode step")
	}
	for _, c := range forkRepoEventCases {
		ctx := ghEventContext(t, c.github, c.event, c.extra)
		repo := c.github["repository"].(string)

		env := map[string]string{"BAZEL_TEST_MINT": "ro", "GITHUB_REPOSITORY": repo}
		for k, v := range decide.Env {
			env[k] = interpolateGHTyped(t, v, ctx)
		}
		mode, _, summary, curlLog, err := multiLaneDecideFull(t, decide.Run, env)
		if err != nil {
			t.Errorf("%s: decide failed: %v", c.name, err)
			continue
		}
		if mode != c.mode {
			t.Errorf("%s: mode %q, want %q (decide env %v)", c.name, mode, c.mode, env)
		}
		if said := strings.Contains(summary, "Fork repository's own CI ("+repo+")"); said == c.upstream {
			t.Errorf("%s: summary %q; want the fork-repository line exactly outside gastownhall", c.name, summary)
		}
		if !c.upstream && curlLog != "" {
			t.Errorf("%s: a fork repository's own CI asked the mint: %q", c.name, curlLog)
		}

		// Runners, with the jobs' ifs evaluated in the decided mode.
		jobCtx := maps.Clone(ctx)
		maps.Copy(jobCtx, map[string]any{
			"needs.rbe.outputs.mode": mode, "needs.rbe.outputs.lanes": `["unit"]`,
			"needs.rbe.outputs.rrc": "off", "needs.rbe.result": "success",
		})
		for _, id := range slices.Sorted(maps.Keys(wf.Jobs)) {
			job := wf.Jobs[id]
			if v, err := evalGHExprTyped(job.If, jobCtx); job.If != "" && (err != nil || !ghTruthy(v)) {
				if err != nil {
					t.Errorf("%s: job %s if %q: %v", c.name, id, job.If, err)
				}
				continue // never starts in this run: needs no runner
			}
			for _, lane := range []string{"unit", "acceptance", "integration-smoke"} {
				jobCtx["matrix.lane"] = lane
				got := interpolateGHTyped(t, job.RunsOn, jobCtx)
				if c.upstream && !strings.HasPrefix(got, "blacksmith-") {
					t.Errorf("%s: job %s (lane %s) runs-on %q, want a Blacksmith label upstream", c.name, id, lane, got)
				}
				if !c.upstream && got != "ubuntu-latest" {
					t.Errorf("%s: job %s (lane %s) runs-on %q in mode %s, want ubuntu-latest (no Blacksmith in a fork)", c.name, id, lane, got, mode)
				}
			}
		}

		// review-formulas.yml decides alike.
		dir := t.TempDir()
		output := filepath.Join(dir, "output")
		rfEnv := map[string]string{"GITHUB_OUTPUT": output, "GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary")}
		for k, v := range rfMode.Env {
			rfEnv[k] = interpolateGHTyped(t, v, ctx)
		}
		if out, err := runWorkflowStepScript(t, dir, rfMode.Run, rfEnv); err != nil {
			t.Errorf("%s: review-formulas mode step: %v\n%s", c.name, err, out)
			continue
		}
		if got, _ := readStepOutput(t, output, "mode"); got != c.rfMode {
			t.Errorf("%s: review-formulas mode %q, want %q (env %v)", c.name, got, c.rfMode, rfEnv)
		}
	}
}

// TestBazelMultiLaneForkFallback: a fork lane (mode fork-ro/fork-rw) whose
// rbe-fork certificate the mint refuses after the rbe job saw it open falls
// back to the read-only fork cache rather than failing the required gate:
// the first setup-bazel is continue-on-error in the fork modes alone, a
// second one with BAZEL_FORK_CACHE runs exactly when it failed, and the
// steps a locally executing lane needs (Go at /usr/local/go, the zstd
// probe) run for that fallback as for mode cache.
func TestBazelMultiLaneForkFallback(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	lane := wf.Jobs["lane"]
	const failed = "steps.bazel.outcome == 'failure' && startsWith(needs.rbe.outputs.mode, 'fork-')"
	var primary, fallback *multiLaneStep
	setups := 0
	for i, s := range lane.Steps {
		if s.Uses != setupBazelUses {
			continue
		}
		setups++
		switch s.ID {
		case "bazel":
			primary = &lane.Steps[i]
		case "bazel-fallback":
			fallback = &lane.Steps[i]
		}
	}
	if setups != 2 || primary == nil || fallback == nil {
		t.Fatalf("lane job: want setup-bazel steps bazel and bazel-fallback, got %d", setups)
	}
	if primary.ContinueOnError != "${{ startsWith(needs.rbe.outputs.mode, 'fork-') }}" {
		t.Errorf("lane setup-bazel continue-on-error %q; want it in the fork modes alone (a trusted or cache setup failure fails the lane)", primary.ContinueOnError)
	}
	if fallback.If != failed || !reflect.DeepEqual(fallback.Env, map[string]string{"BAZEL_FORK_CACHE": "true"}) || fallback.ContinueOnError != "" {
		t.Errorf("lane fallback setup-bazel: if %q, env %v, continue-on-error %q; want if %q, env BAZEL_FORK_CACHE=true only, failing the lane if it fails",
			fallback.If, fallback.Env, fallback.ContinueOnError, failed)
	}
	local := "needs.rbe.outputs.mode == 'cache' || needs.rbe.outputs.mode == 'local' || steps.bazel-fallback.outcome == 'success'"
	goSteps := 0
	for _, s := range lane.Steps {
		if strings.HasPrefix(s.Uses, "actions/setup-go@") || s.Name == "Provide /usr/local/go for locally run tests" {
			goSteps++
			if s.If != local {
				t.Errorf("lane step %q if %q, want %q", s.Name+s.Uses, s.If, local)
			}
		}
		// Push-to-main steps (the runner cache save) never see a fork mode.
		if strings.Contains(s.If, "steps.bazel.outcome == 'success'") && !strings.Contains(s.If, "steps.bazel-fallback.outcome == 'success'") &&
			!strings.Contains(s.If, "github.event_name == 'push'") {
			t.Errorf("lane step %q keys on the first setup-bazel alone (%q); a fallback lane set Bazel up too", s.Name, s.If)
		}
	}
	if goSteps != 2 {
		t.Errorf("lane job: %d Go steps for locally run tests, want setup-go and the /usr/local/go link", goSteps)
	}
}

// TestBazelMultiLaneCoverageUploadsToCodecov: nightly (schedule) or
// dispatch coverage reports the combined lcov to Codecov under flag
// bazel-unit, kept apart from the go-test arm's flags.
func TestBazelMultiLaneCoverageUploadsToCodecov(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	cov := wf.Jobs["coverage"]
	if !strings.HasPrefix(cov.If, "(github.event_name == 'schedule' || github.event_name == 'workflow_dispatch') && github.ref == 'refs/heads/main'") {
		t.Errorf("coverage if %q; want nightly schedule or dispatch, main only", cov.If)
	}
	n := 0
	for _, s := range cov.Steps {
		if !strings.HasPrefix(s.Uses, "codecov/codecov-action@") {
			continue
		}
		n++
		want := map[string]string{
			"files":   "bazel-out/_coverage/_coverage_report.dat",
			"flags":   "bazel-unit",
			"token":   "${{ secrets.CODECOV_TOKEN }}",
			"verbose": "true",
		}
		if !reflect.DeepEqual(s.With, want) {
			t.Errorf("Codecov upload with %v, want %v", s.With, want)
		}
	}
	if n != 1 {
		t.Errorf("coverage job has %d Codecov uploads, want 1", n)
	}
}

// TestBazelMultiLaneCoverageRunsOnEightVCPU: the coverage job's Bazel client
// gets 8 vCPU, as the unit lane that runs the same //... graph does. No other
// job builds the coverage configuration, so the first nightly after a Go SDK
// or worker-env bump re-executes the whole graph remotely, and a remote
// client admits one remote action build or input upload per processor at a
// time (Bazel's --experimental_throttle_remote_action_building). On 2 vCPU
// that cold run needed about 100 minutes and was canceled at the job's
// 90-minute budget after every such bump, 2026-10-09 to 2026-12-15, while the
// farm's workers sat idle (ga-8pswprou).
func TestBazelMultiLaneCoverageRunsOnEightVCPU(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	if got, want := wf.Jobs["coverage"].RunsOn, "blacksmith-8vcpu-ubuntu-2404"; got != want {
		t.Errorf("coverage runs-on = %q, want %q: a cold-cache coverage run on a smaller client outlasts the job's budget", got, want)
	}
}

// ciAnalyticsRunTemplateRE finds a GitHub Actions expression (${{ ... }})
// inside a `run:` block: ci_analytics_extract.py's arguments must come from
// $LANE/$MODE/$CHECK_RUN_ID/$PR_HINT shell variables (set in `env:`, which
// GitHub Actions substitutes before the shell ever sees them), never a raw
// ${{ }} expression spliced into the command line itself.
var ciAnalyticsRunTemplateRE = regexp.MustCompile(`\$\{\{`)

// ciAnalyticsUploadPathForbidden rejects an upload `path` that would leak
// the raw BEP file, the uncompressed/compressed exec log, or the profile
// (as opposed to the redacted ci-analytics.json summary this step produces).
var ciAnalyticsUploadPathForbidden = regexp.MustCompile(`bazel-exec\.log|bazel-profile\.json|bazel-bep\.json`)

// TestCIAnalyticsStepsAreSafeAndBounded: the rbe-ci-bep-analytics-design.md
// "CI analytics summary" step (ci_analytics_extract.py) and its upload, in
// both the lane job and the coverage job, must stay strictly
// reporting-only: continue-on-error, a short timeout so a parser bug can
// never make the step (or the job) run long, no raw GitHub Actions
// expression spliced into the shell command (only validated $ENV_VARS,
// never a string this extractor would have to re-validate itself), and an
// upload name/path that can't be confused with the raw artifacts the
// extractor is specifically there to avoid uploading.
func TestCIAnalyticsStepsAreSafeAndBounded(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	const maxTimeoutMinutes = 3

	check := func(jobName string, job multiLaneJob, wantUploadName string) {
		summaryIdx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.Name == "CI analytics summary" })
		uploadIdx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.Name == "Upload CI analytics summary" })
		if summaryIdx < 0 || uploadIdx < 0 {
			t.Fatalf("%s job: missing CI analytics summary/upload steps", jobName)
		}
		summary := job.Steps[summaryIdx]
		if summary.ContinueOnError != "true" {
			t.Errorf("%s job %q: continue-on-error %q, want \"true\"", jobName, summary.Name, summary.ContinueOnError)
		}
		if summary.TimeoutMinutes <= 0 || summary.TimeoutMinutes > maxTimeoutMinutes {
			t.Errorf("%s job %q: timeout-minutes %d, want 1-%d", jobName, summary.Name, summary.TimeoutMinutes, maxTimeoutMinutes)
		}
		if ciAnalyticsRunTemplateRE.MatchString(summary.Run) {
			t.Errorf("%s job %q: run: contains a ${{ }} expression; use env: and a shell variable instead:\n%s", jobName, summary.Name, summary.Run)
		}
		//nolint:misspell // GitHub Actions spells it cancelled()
		if !strings.Contains(summary.If, "!cancelled()") {
			t.Errorf("%s job %q: if %q does not require !cancelled(); always() also runs after a workflow cancellation", jobName, summary.Name, summary.If)
		}

		upload := job.Steps[uploadIdx]
		if upload.ContinueOnError != "true" {
			t.Errorf("%s job %q: continue-on-error %q, want \"true\"", jobName, upload.Name, upload.ContinueOnError)
		}
		//nolint:misspell // GitHub Actions spells it cancelled()
		if !strings.Contains(upload.If, "!cancelled()") {
			t.Errorf("%s job %q: if %q does not require !cancelled()", jobName, upload.Name, upload.If)
		}
		if upload.With["name"] != wantUploadName {
			t.Errorf("%s job %q: upload name %q, want %q", jobName, upload.Name, upload.With["name"], wantUploadName)
		}
		if ciAnalyticsUploadPathForbidden.MatchString(upload.With["path"]) {
			t.Errorf("%s job %q: upload path %q names a raw artifact (exec log, profile, or BEP), not the redacted summary", jobName, upload.Name, upload.With["path"])
		}
	}

	check("lane", wf.Jobs["lane"], "ci-analytics-${{ matrix.lane }}-${{ github.run_attempt }}")
	check("coverage", wf.Jobs["coverage"], "ci-analytics-coverage-${{ github.run_attempt }}")

	// CHECK_RUN_ID must come from the real job.check_run_id context, not a
	// github.run_id substitution (the design's contract with S4; actionlint
	// recognized job.check_run_id starting at v1.7.8).
	for _, jobName := range []string{"lane", "coverage"} {
		job := wf.Jobs[jobName]
		idx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.Name == "CI analytics summary" })
		if idx < 0 {
			t.Fatalf("%s job: missing CI analytics summary step", jobName)
		}
		if got := job.Steps[idx].Env["CHECK_RUN_ID"]; got != "${{ job.check_run_id }}" {
			t.Errorf("%s job CI analytics summary: CHECK_RUN_ID %q, want %q", jobName, got, "${{ job.check_run_id }}")
		}
	}
}

// TestBazelProfileArtifactStepsAreSafeAndBounded: the flame-graph profile
// artifact (bes-observability-design.md §7, TESTING.md "Flame graphs"), in
// both the lane job and the coverage job, is reporting only and public: the
// prepare step and its upload are continue-on-error, skipped on a canceled
// run and time-bounded; the upload is a 7-day bazel-profile-* artifact
// (never bazel-bep-*, which bep-summary downloads) of the gzipped copy
// alone, never the raw profile, BEP or exec log. The prepare script itself uploads a
// clean profile, refuses a secret-shaped one and tolerates a missing one.
func TestBazelProfileArtifactStepsAreSafeAndBounded(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	for jobName, wantName := range map[string]string{
		"lane":     "bazel-profile-${{ matrix.lane }}-${{ github.run_attempt }}",
		"coverage": "bazel-profile-coverage-${{ github.run_attempt }}",
	} {
		job := wf.Jobs[jobName]
		testIdx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.ID == "test" })
		prepIdx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.Name == "Prepare Bazel profile artifact" })
		upIdx := slices.IndexFunc(job.Steps, func(s multiLaneStep) bool { return s.Name == "Upload Bazel profile" })
		if testIdx < 0 || prepIdx < testIdx || upIdx != prepIdx+1 {
			t.Fatalf("%s job: want the test step, then \"Prepare Bazel profile artifact\" directly followed by \"Upload Bazel profile\" (test %d, prepare %d, upload %d)", jobName, testIdx, prepIdx, upIdx)
		}
		prep, up := job.Steps[prepIdx], job.Steps[upIdx]
		//nolint:misspell // GitHub Actions spells it cancelled()
		if prep.ID != "profile-artifact" || prep.If != "!cancelled() && steps.test.outcome != 'skipped'" ||
			prep.ContinueOnError != "true" || prep.TimeoutMinutes <= 0 || prep.TimeoutMinutes > 2 {
			t.Errorf("%s job %q: id %q if %q continue-on-error %q timeout-minutes %d; want id profile-artifact, !cancelled() after a test step that ran, continue-on-error, 1-2 minutes",
				jobName, prep.Name, prep.ID, prep.If, prep.ContinueOnError, prep.TimeoutMinutes)
		}
		if ciAnalyticsRunTemplateRE.MatchString(prep.Run) {
			t.Errorf("%s job %q: run: contains a ${{ }} expression; use env: instead", jobName, prep.Name)
		}
		//nolint:misspell // GitHub Actions spells it cancelled()
		if up.If != "!cancelled() && steps.profile-artifact.outcome == 'success'" || up.ContinueOnError != "true" ||
			up.TimeoutMinutes <= 0 || up.TimeoutMinutes > 2 || !strings.HasPrefix(up.Uses, "actions/upload-artifact@") {
			t.Errorf("%s job %q: if %q continue-on-error %q timeout-minutes %d uses %q; want a continue-on-error, 1-2 minute upload-artifact after a successful prepare",
				jobName, up.Name, up.If, up.ContinueOnError, up.TimeoutMinutes, up.Uses)
		}
		want := map[string]string{
			"name":              wantName,
			"path":              "${{ runner.temp }}/profile-upload/",
			"retention-days":    "7",
			"if-no-files-found": "ignore",
			"compression-level": "0",
			"overwrite":         "true",
		}
		if !reflect.DeepEqual(up.With, want) {
			t.Errorf("%s job %q: with %v, want %v", jobName, up.Name, up.With, want)
		}
		if strings.HasPrefix(up.With["name"], "bazel-bep-") || ciAnalyticsUploadPathForbidden.MatchString(up.With["path"]) {
			t.Errorf("%s job %q: name %q / path %q collides with the BEP artifacts or names a raw file", jobName, up.Name, up.With["name"], up.With["path"])
		}

		dir := t.TempDir()
		env := map[string]string{"RUNNER_TEMP": dir, "LANE": jobName}
		gz := filepath.Join(dir, "profile-upload", "bazel-profile-"+jobName+".json.gz")
		if out, err := runWorkflowStepScript(t, dir, prep.Run, env); err != nil {
			t.Fatalf("%s job %q without a profile: %v\n%s", jobName, prep.Name, err, out)
		}
		if _, err := os.Stat(gz); !os.IsNotExist(err) {
			t.Errorf("%s job %q: wrote %s without a profile", jobName, prep.Name, gz)
		}
		profile := filepath.Join(dir, "bazel-profile.json")
		clean := `{"otherData":{"bazel_version":"9.3.1"},"traceEvents":[` + "\n" + `{"name":"//cmd/gc:gc_test","cat":"action processing","ph":"X","ts":1,"dur":2}]}` + "\n"
		if err := os.WriteFile(profile, []byte(clean), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := runWorkflowStepScript(t, dir, prep.Run, env); err != nil {
			t.Fatalf("%s job %q with a clean profile: %v\n%s", jobName, prep.Name, err, out)
		}
		if got, err := gunzipFile(gz); err != nil || got != clean {
			t.Errorf("%s job %q: %s is not the gzipped profile (err %v)", jobName, prep.Name, gz, err)
		}
		for _, secret := range []string{
			`"name":"fetching: https://user:pw@example.com/x"`,
			`"args":{"x":"-----BEGIN PRIVATE KEY-----"}`,
			`"args":{"x":"GITHUB_TOKEN=abc"}`,
			`"name":"rbe-west.ops.gascity.com"`,
			`"args":{"x":"https://example.com/x?token=abc"}`,
			`"args":{"x":"ghs_0123456789abcdefghijABCDEFGHIJ"}`,
		} {
			if err := os.RemoveAll(filepath.Join(dir, "profile-upload")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(profile, []byte(clean+secret+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runWorkflowStepScript(t, dir, prep.Run, env)
			if err != nil || !strings.Contains(out, "::warning title=bazel profile not uploaded::") {
				t.Errorf("%s job %q with %s: err %v, want a warning and exit 0:\n%s", jobName, prep.Name, secret, err, out)
			}
			if _, err := os.Stat(gz); !os.IsNotExist(err) {
				t.Errorf("%s job %q: uploaded a profile carrying %s", jobName, prep.Name, secret)
			}
		}
	}
}

// gunzipFile returns the decompressed contents of a gzip file.
func gunzipFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only
	zr, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(zr)
	return string(b), err
}

// TestBazelWorkerHostFetchAlwaysRuns: the worker-host job fetches the PR's
// pinned rbe-worker on every run, pin-moved or not (fix 3), so H5 always
// has the fetched history to walk; only the H5 range check and the measure
// step stay gated. A permissive "accept either" if: would let this job
// silently stop fetching once nobody notices a tightened measure-only
// gate; pin the exact conditions instead. The worker code is the pinned
// rbe-worker's alone (S5): the fetch takes no source input, and no step
// reads or compares against a gascity copy of it. On every run, after H5
// and the fetch, the pinned rbe-worker's product-check (§5.6) checks this
// checkout's side of the contract, even when the measurement failed.
func TestBazelWorkerHostFetchAlwaysRuns(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	job, ok := wf.Jobs["worker-host"]
	if !ok {
		t.Fatalf("%s: no worker-host job", bazelMultiLaneWorkflow)
	}
	// Fetched rbe-worker code runs in this job: no job-wide env (a token
	// there would reach it) and no job-level continue-on-error (the gate
	// requires the job's own success).
	if len(job.Env) != 0 || job.ContinueOnError != "" {
		t.Errorf("worker-host: job env %v, continue-on-error %q; want neither", job.Env, job.ContinueOnError)
	}
	byName := map[string]multiLaneStep{}
	for _, s := range job.Steps {
		byName[s.Name] = s
		if strings.Contains(s.Run, "tools/rbe/") && !strings.Contains(s.Run, "tools/rbe/worker-env-drift preflight ") {
			t.Errorf("worker-host step %q reads tools/rbe beyond the client preflight; the worker code is the pinned rbe-worker's:\n%s", s.Name, s.Run)
		}
	}

	fetch, ok := byName["Fetch the PR's pinned rbe-worker"]
	if !ok {
		t.Fatalf("worker-host: no %q step", "Fetch the PR's pinned rbe-worker")
	}
	if fetch.If != "" {
		t.Errorf("worker-host fetch step: if %q, want unconditional (runs on every worker-host run)", fetch.If)
	}
	if fetch.Uses != "./.github/actions/rbe-worker" || len(fetch.With) != 0 {
		t.Errorf("worker-host fetch step: uses %q with %v, want ./.github/actions/rbe-worker with no inputs (always pinned)", fetch.Uses, fetch.With)
	}

	measure, ok := byName["Measure this Blacksmith host against the PR's manifest"]
	if !ok {
		t.Fatalf("worker-host: no %q step", "Measure this Blacksmith host against the PR's manifest")
	}
	wantMeasureIf := "steps.host.outputs.measure == 'true' || steps.pins.outputs.pin-changed == 'true'"
	if measure.If != wantMeasureIf {
		t.Errorf("worker-host measure step: if %q, want %q", measure.If, wantMeasureIf)
	}
	if measure.Env["RBE_WORKER_REVISION"] != "${{ steps.rbe-worker.outputs.sha }}" {
		t.Errorf("worker-host measure step: RBE_WORKER_REVISION %q, want the fetched sha", measure.Env["RBE_WORKER_REVISION"])
	}
	// The script it runs is the fetched tree's, never a path in this
	// checkout.
	if measure.Env["RBE_WORKER_DIR"] != "${{ steps.rbe-worker.outputs.dir }}" || measure.Env["WORKER_MODE"] != "measure" {
		t.Errorf("worker-host measure step: RBE_WORKER_DIR %q WORKER_MODE %q, want the fetched dir and measure", measure.Env["RBE_WORKER_DIR"], measure.Env["WORKER_MODE"])
	}
	if got := strings.TrimSpace(measure.Run); got != `"$RBE_WORKER_DIR/blacksmith-worker.sh"` {
		t.Errorf("worker-host measure step: run %q, want \"$RBE_WORKER_DIR/blacksmith-worker.sh\"", got)
	}

	if measure.ID != "measure" {
		t.Errorf("worker-host measure step: id %q, want measure (product-check reads its outcome)", measure.ID)
	}

	// §5.6: the pinned rbe-worker's product-check, worker items, against
	// this checkout, on the Go of go.mod. On every run, not only when the
	// host moved, so a .bazelrc or manifest change that breaks the contract
	// fails; never after H5 or the fetch failed (a non-empty fetched dir is
	// fetch.sh's last output), but still after a failed measurement.
	const contractIf = "${{ (success() || steps.measure.outcome == 'failure') && steps.rbe-worker.outputs.dir != '' }}"
	h5At, measureAt, contractAt, setupGoAt, setupGos := -1, -1, -1, -1, 0
	for i, s := range job.Steps {
		switch {
		case s.Name == "Every commit in the bump range is signed, merged and verified (H5)":
			h5At = i
		case s.Name == measure.Name:
			measureAt = i
		case s.Name == "Product contract against the pinned rbe-worker":
			contractAt = i
		case strings.HasPrefix(s.Uses, "actions/setup-go@"):
			setupGoAt = i
			setupGos++
		}
	}
	if contractAt < 0 || setupGos != 1 {
		t.Fatalf("worker-host: %d setup-go steps, product-check step %d; want exactly one setup-go and the product-check step", setupGos, contractAt)
	}
	if h5At < 0 || h5At >= measureAt || measureAt >= setupGoAt || setupGoAt >= contractAt {
		t.Errorf("worker-host: H5 %d, measure %d, setup-go %d, product-check %d; want them in that order", h5At, measureAt, setupGoAt, contractAt)
	}
	setupGo, contract := job.Steps[setupGoAt], job.Steps[contractAt]
	// Neither may swallow a failure: a broken contract must fail the job.
	if setupGo.ContinueOnError != "" || contract.ContinueOnError != "" {
		t.Errorf("worker-host: setup-go continue-on-error %q, product-check continue-on-error %q; want neither", setupGo.ContinueOnError, contract.ContinueOnError)
	}
	if setupGo.If != contractIf || setupGo.With["go-version-file"] != "go.mod" || setupGo.With["cache"] != "false" {
		t.Errorf("worker-host setup-go: if %q with %v; want if %q, go-version-file go.mod, cache false", setupGo.If, setupGo.With, contractIf)
	}
	if contract.If != contractIf {
		t.Errorf("worker-host product-check step: if %q, want %q", contract.If, contractIf)
	}
	if len(contract.Env) != 1 || contract.Env["RBE_WORKER_DIR"] != "${{ steps.rbe-worker.outputs.dir }}" {
		t.Errorf("worker-host product-check step: env %v, want RBE_WORKER_DIR from the fetch step alone (no token)", contract.Env)
	}
	if want := `cd "$RBE_WORKER_DIR/.." && go run ./cmd/product-check -product-root "$GITHUB_WORKSPACE" -skip-client`; strings.TrimSpace(contract.Run) != want {
		t.Errorf("worker-host product-check step: run %q, want %q", contract.Run, want)
	}

	h5, ok := byName["Every commit in the bump range is signed, merged and verified (H5)"]
	if !ok {
		t.Fatalf("worker-host: no H5 step")
	}
	if h5.If != "steps.pins.outputs.pin-changed == 'true'" {
		t.Errorf("worker-host H5 step: if %q, want gated on pin-changed only", h5.If)
	}
	if !strings.Contains(h5.Run, ".github/actions/rbe-worker/h5.sh") {
		t.Errorf("worker-host H5 step: run %q, want it to call .github/actions/rbe-worker/h5.sh", h5.Run)
	}
	// S3 re-review: values pass through env:, not ${{ }} interpolated
	// straight into run: (an attacker-controlled pin-range value spliced
	// into the shell command line, rather than handed to it as an
	// environment variable, is a shell-injection risk h5.sh's own args
	// never needed to worry about until the workflow started doing this).
	if strings.Contains(h5.Run, "${{") {
		t.Errorf("worker-host H5 step: run %q contains ${{ }} interpolation; pass values through env: instead", h5.Run)
	}
	wantH5Env := map[string]string{
		"WORKER_REPO_DIR": "${{ steps.rbe-worker.outputs.dir }}",
		"OLD_SHA":         "${{ steps.pins.outputs.old }}",
		"NEW_SHA":         "${{ steps.rbe-worker.outputs.sha }}",
	}
	for k, want := range wantH5Env {
		if got := h5.Env[k]; got != want {
			t.Errorf("worker-host H5 step: env[%s] = %q, want %q", k, got, want)
		}
	}
}

// TestBazelLaneHasNoOwnMeasureStep: fix 10, now that worker-host (fix 3)
// measures this host on every pin bump: the lane job's own Blacksmith
// measure step (bazel.yml §5.4's old location) is gone, not duplicated.
func TestBazelLaneHasNoOwnMeasureStep(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	lane, ok := wf.Jobs["lane"]
	if !ok {
		t.Fatalf("%s: no lane job", bazelMultiLaneWorkflow)
	}
	for _, s := range lane.Steps {
		if strings.Contains(s.Run, "blacksmith-worker.sh") {
			t.Errorf("lane job step %q still runs blacksmith-worker.sh; worker-host (fix 3) now covers this measurement", s.Name)
		}
	}
}

// TestForkRepositoryCINeverReadsRBECache: in mode local (a fork repository's
// own CI, or rbe=off) nothing in bazel.yml or review-formulas.yml reaches
// rbe-cache: no setup-bazel step gets BAZEL_FORK_CACHE (whose rc selects
// --config=fork-cache and runs its probes), the lanes' zstd and remote repo
// contents cache probe steps and the fork-cache fallback do not run, and
// BUILD files in sync passes no --config=fork-cache to make bazel-sync. Mode
// cache keeps the read-only cache everywhere it had it. The local half holds
// for every setup-bazel step in every workflow (forkRepositorySetupBazelSweep).
func TestForkRepositoryCINeverReadsRBECache(t *testing.T) {
	forkRepositorySetupBazelSweep(t)

	wf := readMultiLaneWorkflow(t)
	ctx := func(mode, pinRemote string) map[string]string {
		return map[string]string{
			"needs.rbe.outputs.mode":             mode,
			"needs.rbe.outputs.tier":             "",
			"needs.rbe.outputs.rrc":              "off",
			"matrix.lane":                        "unit",
			"steps.pin.outputs.remote":           pinRemote,
			"steps.worker-env.outputs.pin-moved": "false",
			// Adversarial: as if the first setup-bazel had failed, so the
			// fork-cache fallback would run if its condition let it.
			"steps.bazel.outcome":          "failure",
			"steps.bazel-fallback.outcome": "skipped",
		}
	}
	// The sync job's pin step says remote only in mode remote.
	for _, mp := range []struct{ mode, pinRemote string }{{"local", "false"}, {"cache", "false"}, {"remote", "true"}, {"remote", "false"}} {
		mode, pinRemote := mp.mode, mp.pinRemote
		c := ctx(mode, pinRemote)
		for _, id := range []string{"lane", "sync-check"} {
			for _, s := range wf.Jobs[id].Steps {
				_, syncFlags := s.Env["BAZEL_SYNC_FLAGS"]
				probe := s.Name == bazelForkRRCReadStep
				if s.Uses != setupBazelUses && !syncFlags && !probe {
					continue
				}
				// The evaluator has no startsWith; no mode here is a fork mode.
				if !evalGHIf(t, strings.ReplaceAll(s.If, "startsWith(needs.rbe.outputs.mode, 'fork-')", "false"), c) {
					continue
				}
				name := id + " step " + s.Name + s.ID
				if s.Uses == setupBazelUses {
					got := interpolateGH(t, s.Env["BAZEL_FORK_CACHE"], c)
					// Mode cache: the read-only cache. Mode remote: none,
					// except sync-check off the default branch's pin.
					want := map[string]string{"local": "", "cache": "true", "remote": ""}[mode]
					if mode == "remote" && id == "sync-check" && pinRemote == "false" {
						want = "true"
					}
					if got != want {
						t.Errorf("mode %s, pin remote %s: %s BAZEL_FORK_CACHE = %q, want %q", mode, pinRemote, name, got, want)
					}
				}
				if mode == "local" && probe {
					t.Errorf("mode local: %s probes rbe-cache", name)
				}
				if flags, ok := s.Env["BAZEL_SYNC_FLAGS"]; ok {
					got := interpolateGH(t, flags, c)
					want := map[string]string{"local": "", "cache": "--config=fork-cache", "remote": "--config=fork-cache"}[mode]
					if pinRemote == "true" {
						want = "--config=remote-exec"
					}
					if got != want {
						t.Errorf("mode %s, pin remote %s: %s BAZEL_SYNC_FLAGS = %q, want %q", mode, pinRemote, name, got, want)
					}
				}
			}
		}
	}

	// review-formulas.yml decides its own mode: local in a fork repository's
	// own CI whatever else holds, and no BAZEL_FORK_CACHE then.
	rf := readCriticalPathWorkflow(t, "review-formulas.yml")
	var decide *ciCriticalPathStep
	for i, s := range rf.Jobs["gate"].Steps {
		if s.ID == "mode" {
			decide = &rf.Jobs["gate"].Steps[i]
		}
	}
	if decide == nil {
		t.Fatal("review-formulas.yml gate job has no mode step")
	}
	if got := decide.Env["FORK_REPO"]; got != multiLaneForkRepoValue {
		t.Errorf("review-formulas.yml mode step env FORK_REPO = %q, want %q", got, multiLaneForkRepoValue)
	}
	for _, c := range []struct {
		name     string
		env      map[string]string
		wantMode string
	}{
		{"gastownhall push, farm on", map[string]string{"EVENT_NAME": "push"}, "remote"},
		{"gastownhall push, farm off", map[string]string{"EVENT_NAME": "push", "RBE_VAR_ON": "false"}, "cache"},
		{"fork head via the label dispatcher", map[string]string{"EVENT_NAME": "workflow_dispatch", "DISPATCH_HEAD_REPO": "someone/gascity"}, "cache"},
		{"fork PR into gascity", map[string]string{"EVENT_NAME": "pull_request", "PR_HEAD_REPO": "someone/gascity"}, "cache"},
		{"fork repository's own push", map[string]string{"EVENT_NAME": "push", "FORK_REPO": "true", "REPO": "someone/gascity", "RBE_VAR_ON": "false", "HAS_EXECUTOR": "false"}, "local"},
		{"fork repository's own push, var and secret somehow", map[string]string{"EVENT_NAME": "push", "FORK_REPO": "true", "REPO": "someone/gascity"}, "local"},
		{"fork repository's own PR", map[string]string{"EVENT_NAME": "pull_request", "FORK_REPO": "true", "REPO": "someone/gascity", "PR_HEAD_REPO": "someone/gascity", "HAS_EXECUTOR": "false"}, "local"},
	} {
		dir := t.TempDir()
		output, summary := filepath.Join(dir, "output"), filepath.Join(dir, "summary")
		env := map[string]string{
			"FORK_REPO": "false", "RBE_VAR_ON": "true", "HAS_EXECUTOR": "true", "EVENT_NAME": "push",
			"PR_HEAD_REPO": "", "DISPATCH_HEAD_REPO": "", "REPO": "gastownhall/gascity",
			"GITHUB_OUTPUT": output, "GITHUB_STEP_SUMMARY": summary,
		}
		maps.Copy(env, c.env)
		if out, err := runWorkflowStepScript(t, dir, decide.Run, env); err != nil {
			t.Errorf("%s: review-formulas mode step: %v\n%s", c.name, err, out)
			continue
		}
		mode, _ := readStepOutput(t, output, "mode")
		if mode != c.wantMode {
			t.Errorf("%s: review-formulas mode %q, want %q", c.name, mode, c.wantMode)
		}
		s, _ := os.ReadFile(summary)
		if said := strings.Contains(string(s), "Fork repository's own CI (someone/gascity): local, no rbe-cache"); said != (c.wantMode == "local") {
			t.Errorf("%s: review-formulas summary %q; want the fork-repository line exactly in mode local", c.name, s)
		}
		var setup *ciCriticalPathStep
		for i, st := range rf.Jobs["review-formulas-shard"].Steps {
			if st.Uses == setupBazelUses {
				setup = &rf.Jobs["review-formulas-shard"].Steps[i]
			}
		}
		if setup == nil {
			t.Fatal("review-formulas.yml shard has no setup-bazel step")
		}
		got := interpolateGH(t, setup.Env["BAZEL_FORK_CACHE"], map[string]string{"needs.gate.outputs.mode": mode})
		if want := map[string]string{"remote": "", "cache": "true", "local": ""}[mode]; got != want {
			t.Errorf("%s: review-formulas mode %s BAZEL_FORK_CACHE = %q, want %q", c.name, mode, got, want)
		}
	}
}

// forkLocalCtx: every fact a workflow's setup-bazel step (or a step passing
// BAZEL_SYNC_FLAGS) may read, in mode local: each workflow's mode output
// (bazel.yml's rbe job, review-formulas.yml's gate job) says local, and the
// rest is adversarial (the first setup-bazel failed, so a fallback would run
// if its condition let it).
var forkLocalCtx = map[string]string{
	"needs.rbe.outputs.mode":             "local",
	"needs.rbe.outputs.tier":             "",
	"needs.rbe.outputs.rrc":              "off",
	"needs.gate.outputs.mode":            "local",
	"matrix.lane":                        "unit",
	"steps.pin.outputs.remote":           "false",
	"steps.worker-env.outputs.pin-moved": "false",
	"steps.bazel.outcome":                "failure",
	"steps.bazel-fallback.outcome":       "skipped",
	"github.event.pull_request.number":   "6969",
}

// ghStartsWithCall: startsWith(<identifier>, '<literal>'), the one function
// the setup-bazel steps' expressions call.
var ghStartsWithCall = regexp.MustCompile(`startsWith\(\s*([A-Za-z0-9_.-]+)\s*,\s*'([^']*)'\s*\)`)

// forkRepositorySetupBazelSweep: in every workflow, every setup-bazel step
// that runs in mode local gets no BAZEL_FORK_CACHE and no BAZEL_FORK_REMOTE,
// and no step's BAZEL_SYNC_FLAGS names --config=fork-cache. Every fact
// those expressions (and the steps' ifs) read must be in forkLocalCtx: an
// unknown one would evaluate as null and could pass by accident, so it
// fails until it is added there with its mode-local value.
func forkRepositorySetupBazelSweep(t *testing.T) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "workflows", "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	type sweepStep struct {
		ID   string            `yaml:"id"`
		Name string            `yaml:"name"`
		If   string            `yaml:"if"`
		Uses string            `yaml:"uses"`
		Env  map[string]string `yaml:"env"`
	}
	// eval resolves startsWith against forkLocalCtx and checks that every
	// identifier in expr (a value with ${{ }}, or a bare if) is known.
	eval := func(where, expr string, bare bool) string {
		expr = ghStartsWithCall.ReplaceAllStringFunc(expr, func(call string) string {
			m := ghStartsWithCall.FindStringSubmatch(call)
			return strconv.FormatBool(strings.HasPrefix(strings.ToLower(forkLocalCtx[m[1]]), strings.ToLower(m[2])))
		})
		bodies := []string{expr}
		if !bare {
			bodies = nil
			for _, m := range ghInterpolation.FindAllStringSubmatch(expr, -1) {
				bodies = append(bodies, m[1])
			}
		}
		for _, body := range bodies {
			toks, err := ghTokenize(ghStatusFuncs.Replace(body))
			if err != nil {
				t.Fatalf("%s: %q: %v", where, expr, err)
			}
			for _, tok := range toks {
				if tok.kind != "ident" || slices.Contains([]string{"true", "false", "null"}, tok.val) {
					continue
				}
				if _, err := strconv.ParseFloat(tok.val, 64); err == nil {
					continue
				}
				if _, ok := forkLocalCtx[tok.val]; !ok {
					t.Errorf("%s reads %s, which forkLocalCtx does not know; add its mode-local value", where, tok.val)
				}
			}
		}
		return expr
	}
	setups := map[string]int{}
	for _, path := range paths {
		file := filepath.Base(path)
		var wf struct {
			Jobs map[string]struct {
				Steps []sweepStep `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal([]byte(readFile(t, filepath.Dir(path), file)), &wf); err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, id := range slices.Sorted(maps.Keys(wf.Jobs)) {
			for _, s := range wf.Jobs[id].Steps {
				where := file + " " + id + " step " + s.Name + s.ID
				flags, syncFlags := s.Env["BAZEL_SYNC_FLAGS"]
				if s.Uses != setupBazelUses && !syncFlags {
					continue
				}
				cond := strings.TrimSpace(s.If)
				cond = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(cond, "${{"), "}}"))
				if cond != "" && !evalGHIf(t, eval(where+" if", cond, true), forkLocalCtx) {
					continue
				}
				if s.Uses == setupBazelUses {
					setups[file]++
					for _, k := range []string{"BAZEL_FORK_CACHE", "BAZEL_FORK_REMOTE"} {
						if got := interpolateGH(t, eval(where+" "+k, s.Env[k], false), forkLocalCtx); got != "" {
							t.Errorf("mode local: %s %s = %q, want empty (no rbe-cache, no rbe-fork in a fork repository's own CI)", where, k, got)
						}
					}
				}
				if syncFlags {
					if got := interpolateGH(t, eval(where+" BAZEL_SYNC_FLAGS", flags, false), forkLocalCtx); strings.Contains(got, "fork-cache") {
						t.Errorf("mode local: %s BAZEL_SYNC_FLAGS = %q, want no --config=fork-cache", where, got)
					}
				}
			}
		}
	}
	// The sweep saw the callers it exists for.
	for _, file := range []string{"bazel.yml", "review-formulas.yml"} {
		if setups[file] == 0 {
			t.Errorf("the setup-bazel sweep found no step running in mode local in %s (saw %v)", file, setups)
		}
	}
}

// splitStrictPathPatterns is the case pattern list the Split-strict paths
// step matches a PR's files against.
func splitStrictPathPatterns(t *testing.T) []string {
	t.Helper()
	run := multiLaneRBEStep(t, readMultiLaneWorkflow(t), "splitpaths").Run
	m := regexp.MustCompile(`(?s)case "\$f" in\s*(.*?)\)\s*\n\s*touched=true`).FindStringSubmatch(run)
	if m == nil {
		t.Fatalf("the splitpaths step has no case pattern list:\n%s", run)
	}
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(m[1], "\\\n", ""), "|") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// caseGlobMatch is a shell case glob match: "*" matches any run of
// characters, slashes included.
func caseGlobMatch(pattern, name string) bool {
	re := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
	return regexp.MustCompile(re).MatchString(name)
}

// TestSplitStrictLaneRunsOnTheRoutingCode: the split-strict lane runs on PRs
// touching any code whose store routing it judges (cmd/gc, the session,
// sling, molecule, orders, dispatch, readywork and api packages, the store
// layer), and not on unrelated changes.
func TestSplitStrictLaneRunsOnTheRoutingCode(t *testing.T) {
	patterns := splitStrictPathPatterns(t)
	touched := func(f string) bool {
		for _, p := range patterns {
			if caseGlobMatch(p, f) {
				return true
			}
		}
		return false
	}
	for _, f := range []string{
		"cmd/gc/cmd_sling.go", "cmd/gc/testdata/split_strict_baseline.tsv",
		"internal/session/manager.go", "internal/sling/sling_core.go", "internal/molecule/molecule.go",
		"internal/orders/store_reads.go", "internal/dispatch/dispatch.go", "internal/readywork/ready.go",
		"internal/api/huma_handlers_beads.go", "internal/beads/memstore.go", "internal/storeref/resolve.go",
	} {
		if !touched(f) {
			t.Errorf("a PR touching %s does not run the split-strict lane", f)
		}
	}
	for _, f := range []string{"docs/reference/cli.md", "internal/runtime/tmux/tmux.go", ".github/workflows/ci.yml"} {
		if touched(f) {
			t.Errorf("a PR touching only %s runs the split-strict lane", f)
		}
	}
	// Every file a baseline row names is code the gate judges: a PR changing
	// it must run the lane, or a fix (or a new misroute) there goes unseen.
	for _, baseline := range []string{"cmd/gc/testdata/split_strict_baseline.tsv", "internal/api/testdata/split_strict_baseline.tsv"} {
		for _, line := range strings.Split(readFile(t, repoRoot(t), baseline), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if f, _, _ := strings.Cut(line, "\t"); !touched(f) {
				t.Errorf("%s names %s, but a PR touching it does not run the split-strict lane", baseline, f)
			}
		}
	}
}

// TestSplitStrictPathsStepJudgesTheChange runs the rbe job's Split-strict
// paths step, fed the env its expressions yield, against a stub gh
// (notifyBeadsGHStub). A pull request's list is its files; a merge group's
// is the compare of the entry's base with its head, in that order (the
// reverse answers "behind" with no files, which would skip the lane on
// every entry). The lane runs when a listed file is on the storage paths,
// when the list cannot be read, and when the compare lists 300 files, the
// most it lists for a whole comparison: a storage file past them is unseen.
func TestSplitStrictPathsStepJudgesTheChange(t *testing.T) {
	step := multiLaneRBEStep(t, readMultiLaneWorkflow(t), "splitpaths")
	const prNumber = "6969"
	prCtx := map[string]string{
		"github.event_name":                "pull_request",
		"github.repository":                mergeQueueRepo,
		"github.event.pull_request.number": prNumber,
	}
	// n files no storage path matches.
	docs := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("docs/file-%03d.md", i)
		}
		return out
	}
	for _, tc := range []struct {
		name, event string
		files       []string // what gh lists; nil: an answer gh cannot read
		want        string
	}{
		{name: "merge group touching cmd/gc", event: "merge_group", files: []string{"docs/x.md", "cmd/gc/x.go"}, want: "true"},
		{name: "merge group touching only the tmux runtime", event: "merge_group", files: []string{"internal/runtime/tmux/x.go"}, want: "false"},
		{name: "merge group whose compare cannot be read", event: "merge_group", want: "true"},
		{name: "merge group compare at its 300-file cap", event: "merge_group", files: docs(300), want: "true"},
		{name: "merge group compare under its cap", event: "merge_group", files: docs(299), want: "false"},
		{name: "pull request touching the store layer", event: "pull_request", files: []string{"internal/beads/memstore.go"}, want: "true"},
		{name: "pull request touching only docs", event: "pull_request", files: []string{"docs/x.md"}, want: "false"},
		{name: "pull request whose files cannot be read", event: "pull_request", want: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := prCtx
			if tc.event == "merge_group" {
				ctx = mergeGroupCtx(nil)
			}
			if !evalGHIf(t, step.If, ctx) {
				t.Fatalf("the step does not run on %s (if %q)", tc.event, step.If)
			}
			gh := newNotifyBeadsGH(t)
			answer := "gh: Server Error (HTTP 500)" // not JSON: gh exits non-zero
			if tc.files != nil {
				entries := make([]map[string]string, len(tc.files))
				for i, f := range tc.files {
					entries[i] = map[string]string{"filename": f}
				}
				b, err := json.Marshal(entries)
				if err != nil {
					t.Fatal(err)
				}
				answer = string(b)
				if tc.event == "merge_group" {
					answer = `{"status":"ahead","files":` + answer + `}`
				}
			}
			if tc.event == "merge_group" {
				gh.write(gh.compare, answer)
			} else {
				gh.write(gh.files, answer)
			}
			env := gh.env()
			for k, v := range step.Env {
				env[k] = interpolateGH(t, v, ctx)
			}
			dir := t.TempDir()
			env["GITHUB_REPOSITORY"] = mergeQueueRepo
			env["GITHUB_OUTPUT"] = filepath.Join(dir, "output")
			env["GITHUB_STEP_SUMMARY"] = filepath.Join(dir, "summary")
			out, err := runWorkflowStepScript(t, dir, step.Run, env)
			if err != nil {
				t.Fatalf("the step failed: %v\n%s", err, out)
			}
			if got, _ := readStepOutput(t, env["GITHUB_OUTPUT"], "touched"); got != tc.want {
				t.Errorf("touched=%q, want %q\n%s", got, tc.want, out)
			}
			gh.checkNoUnexpected()
			calls := gh.lines(gh.log)
			compares := gh.lines(filepath.Join(gh.dir, "compare"))
			if tc.event == "merge_group" {
				want := []string{mergeQueueBaseSHA + "..." + mergeQueueHeadSHA}
				if len(calls) != 1 || !reflect.DeepEqual(compares, want) {
					t.Errorf("gh calls %q comparing %q; want one call comparing %q", calls, compares, want)
				}
			} else {
				files := "repos/" + mergeQueueRepo + "/pulls/" + prNumber + "/files"
				if len(calls) != 1 || len(compares) != 0 || !strings.Contains(calls[0], files) {
					t.Errorf("gh calls %q comparing %q; want one call listing %s", calls, compares, files)
				}
			}
		})
	}
}

// TestBazelSplitStrictLaneGates pins the split-strict lane as gating
// (ga-ylpbsy.94.2): no job-level continue-on-error on the lane job (it would
// keep a red leg out of the required gate's needs.lane.result), none on the
// verdicts step, and the downward ratchet gating the nightly only. The
// nightly alert must find the lane by the lane job's name.
func TestBazelSplitStrictLaneGates(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	lane, ok := wf.Jobs["lane"]
	if !ok {
		t.Fatalf("%s: no lane job", bazelMultiLaneWorkflow)
	}
	if lane.ContinueOnError != "" {
		t.Errorf("lane job continue-on-error %q; want none, so a red split-strict leg fails the required gate", lane.ContinueOnError)
	}
	if lane.Name != "bazel / ${{ matrix.lane }}" {
		t.Errorf("lane job name %q; the split-strict alert matches the leg as \"bazel / split-strict\"", lane.Name)
	}
	steps := map[string]multiLaneStep{}
	for _, s := range lane.Steps {
		steps[s.Name] = s
	}
	if s, ok := steps["Split-strict verdicts"]; !ok || s.ContinueOnError != "" {
		t.Errorf("Split-strict verdicts step present=%v continue-on-error %q; want present and none", ok, s.ContinueOnError)
	}
	if s, ok := steps["Split-strict downward ratchet"]; !ok || s.ContinueOnError != "${{ github.event_name != 'schedule' }}" {
		t.Errorf("Split-strict downward ratchet present=%v continue-on-error %q; want it gating the nightly only", ok, s.ContinueOnError)
	}
	alert, ok := wf.Jobs["split-strict-alert"]
	if !ok {
		t.Fatalf("%s: no split-strict-alert job", bazelMultiLaneWorkflow)
	}
	if len(alert.Steps) != 1 || !strings.Contains(alert.Steps[0].Run, `endswith("bazel / split-strict")`) {
		t.Errorf("split-strict-alert must find the lane leg by its job name (bazel / split-strict)")
	}
}
