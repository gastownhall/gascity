package scripts_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

func TestPreCommitFormatterPreservesFileMode(t *testing.T) {
	repoRoot := repoRoot(t)
	out, source, _, err := runFormatter(t, repoRoot, "golangci-lint has version "+makefileLintPin(t, repoRoot)+" built with go")
	if err != nil {
		t.Fatalf("precommit formatter failed: %v\n%s", err, out)
	}

	info, err := os.Stat(source)
	if err != nil {
		t.Fatalf("stat formatted source: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("formatted source mode = %o, want 644", got)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read formatted source: %v", err)
	}
	if string(content) != "package main\n" {
		t.Fatalf("formatted content = %q, want package main with newline", content)
	}
}

func TestPreCommitFormatterRefusesUnpinnedLinter(t *testing.T) {
	for name, tc := range map[string]struct {
		versionLine string
		reported    string
	}{
		"other version":      {"golangci-lint has version 1.2.3 built with go", "1.2.3"},
		"pin is only prefix": {"golangci-lint has version 9.9.90 built with go", "9.9.90"},
		"unreadable version": {"something else entirely", "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			out, source, fakeLint, err := runFormatterAgainstPin(t, "9.9.9", tc.versionLine)
			if err == nil {
				t.Fatalf("formatter accepted an unpinned golangci-lint:\n%s", out)
			}
			for _, want := range []string{
				fakeLint,
				"is version " + tc.reported,
				"pins 9.9.9",
				"go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v9.9.9",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			content, err := os.ReadFile(source)
			if err != nil {
				t.Fatalf("read source: %v", err)
			}
			if string(content) != "package main" {
				t.Fatalf("source rewritten by an unpinned golangci-lint: %q", content)
			}
		})
	}
}

// Neither version readable must not count as a match.
func TestPreCommitFormatterRefusesWithoutMakefilePin(t *testing.T) {
	out, source, _, err := runFormatterAgainstPin(t, "", "something else entirely")
	if err == nil || !strings.Contains(out, "no GOLANGCI_LINT_VERSION in the Makefile") {
		t.Fatalf("formatter error = %v, want a missing-pin refusal:\n%s", err, out)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	if string(content) != "package main" {
		t.Fatalf("source rewritten without a pin: %q", content)
	}
}

func TestPreCommitFormatterAcceptsVPrefixedPinnedVersion(t *testing.T) {
	out, source, _, err := runFormatterAgainstPin(t, "9.9.9", "golangci-lint has version v9.9.9 built with go")
	if err != nil {
		t.Fatalf("precommit formatter failed: %v\n%s", err, out)
	}
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read formatted source: %v", err)
	}
	if string(content) != "package main\n" {
		t.Fatalf("formatted content = %q, want package main with newline", content)
	}
}

// runFormatterAgainstPin runs a copy of the formatter beside a Makefile that
// pins the given version.
func runFormatterAgainstPin(t *testing.T, pin, versionLine string) (out, source, fakeLint string, err error) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "precommit-format-staged-go"))
	if err != nil {
		t.Fatalf("read formatter: %v", err)
	}
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Makefile"), "GOLANGCI_LINT_VERSION := "+pin+"\n")
	writeTestFile(t, filepath.Join(root, "scripts", "keep"), "")
	writeExecutable(t, filepath.Join(root, "scripts", "precommit-format-staged-go"), string(script))
	return runFormatter(t, root, versionLine)
}

// runFormatter runs root's staged-Go formatter on one unformatted file, with a
// fake golangci-lint first on PATH that reports versionLine.
func runFormatter(t *testing.T, root, versionLine string) (out, source, fakeLint string, err error) {
	t.Helper()
	binDir := t.TempDir()
	fakeLint = filepath.Join(binDir, "golangci-lint")
	writeExecutable(t, fakeLint, fakeFormatterLint(versionLine))

	source = filepath.Join(t.TempDir(), "needs_format.go")
	writeTestFile(t, source, "package main")

	cmd := exec.Command(filepath.Join(root, "scripts", "precommit-format-staged-go"))
	cmd.Dir = root
	cmd.Env = []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"TMPDIR=" + t.TempDir(),
	}
	cmd.Stdin = strings.NewReader(source + "\n")
	combined, err := cmd.CombinedOutput()
	return string(combined), source, fakeLint, err
}

// fakeFormatterLint is a golangci-lint that answers "version" with versionLine
// and "fmt --stdin" by appending a newline.
func fakeFormatterLint(versionLine string) string {
	return `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  version) echo '` + versionLine + `' ;;
  "fmt --stdin") cat; printf '\n' ;;
  *) echo "unexpected golangci-lint args: $*" >&2; exit 2 ;;
esac
`
}

func makefileLintPin(t *testing.T, root string) string {
	t.Helper()
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	for _, line := range strings.Split(string(makefile), "\n") {
		if pin, ok := strings.CutPrefix(line, "GOLANGCI_LINT_VERSION := "); ok {
			return strings.TrimSpace(pin)
		}
	}
	t.Fatal("Makefile has no GOLANGCI_LINT_VERSION line")
	return ""
}

func TestTestFastParallelUsesSanitizedEnvironmentAndMachineAwareConcurrency(t *testing.T) {
	repoRoot := repoRoot(t)
	baseEnv := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "LOCAL_TEST_JOBS=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_CPUS=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_MEMORY_KIB=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_MEMINFO=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_PROC_CGROUP=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_CGROUP_ROOT=") ||
			strings.HasPrefix(entry, "GC_PUSH_GATE_NO_CAP=") ||
			strings.HasPrefix(entry, "PUSH_GATE_MAX_CONCURRENT=") ||
			strings.HasPrefix(entry, "PUSH_GATE_MAX_WAIT_SECONDS=") ||
			strings.HasPrefix(entry, "PUSH_GATE_POLL_SECONDS=") ||
			strings.HasPrefix(entry, "PUSH_GATE_UNRELATED_SENTINEL=") ||
			strings.HasPrefix(entry, "GC_TEST_LOCAL_LOADAVG=") {
			continue
		}
		baseEnv = append(baseEnv, entry)
	}
	tests := []struct {
		name      string
		cpus      string
		memoryKiB string
		makeArgs  []string
		wantJobs  string
		cgroup    string
		limit     string
		current   string
	}{
		{name: "large host uses automatic ceiling", cpus: "192", memoryKiB: "536870912", wantJobs: "16"},
		{name: "memory constrains fanout", cpus: "16", memoryKiB: "12582912", wantJobs: "3"},
		{name: "cpu constrains fanout", cpus: "2", memoryKiB: "67108864", wantJobs: "2"},
		{name: "small machine still runs one job", cpus: "8", memoryKiB: "2097152", wantJobs: "1"},
		{name: "unknown memory preserves safe fallback", cpus: "64", memoryKiB: "0", wantJobs: "3"},
		{name: "nested cgroup v2 ancestor constrains fanout", cpus: "16", wantJobs: "3", cgroup: "v2", limit: "12884901888", current: "0"},
		{name: "nested cgroup v1 ancestor constrains fanout", cpus: "16", wantJobs: "2", cgroup: "v1", limit: "8589934592", current: "0"},
		{name: "hybrid cgroup falls through to v1 memory controller", cpus: "16", wantJobs: "3", cgroup: "hybrid", limit: "12884901888", current: "0"},
		{name: "exhausted cgroup forces one job", cpus: "16", wantJobs: "1", cgroup: "v2", limit: "4294967296", current: "4294967296"},
		{name: "explicit override wins", cpus: "192", memoryKiB: "536870912", makeArgs: []string{"LOCAL_TEST_JOBS=7"}, wantJobs: "7"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"-n"}, tt.makeArgs...)
			args = append(args, "test-fast-parallel")
			cmd := exec.Command("make", args...)
			cmd.Dir = repoRoot
			// This table exercises the cpu/memory/cgroup axes only; pin loadavg=0
			// so a live host's real /proc/loadavg can't shrink the expected job
			// count out from under an unrelated case (ga-04m84s).
			cmd.Env = append(append([]string(nil), baseEnv...),
				"GC_TEST_LOCAL_CPUS="+tt.cpus,
				"GC_TEST_LOCAL_LOADAVG=0",
				"GC_PUSH_GATE_NO_CAP=1",
				"PUSH_GATE_MAX_CONCURRENT=7",
				"PUSH_GATE_MAX_WAIT_SECONDS=13",
				"PUSH_GATE_POLL_SECONDS=2",
				"PUSH_GATE_UNRELATED_SENTINEL=must-not-leak",
			)
			if tt.memoryKiB != "" {
				cmd.Env = append(cmd.Env, "GC_TEST_LOCAL_MEMORY_KIB="+tt.memoryKiB)
			}
			if tt.cgroup != "" {
				cmd.Env = append(cmd.Env, localTestCgroupEnv(t, tt.cgroup, tt.limit, tt.current)...)
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("make -n test-fast-parallel failed: %v\n%s", err, out)
			}
			command := string(out)
			if !strings.Contains(command, "env -i") {
				t.Fatalf("test-fast-parallel recipe should use TEST_ENV env -i wrapper:\n%s", command)
			}
			if !strings.Contains(command, "./scripts/test-local-parallel fast") {
				t.Fatalf("test-fast-parallel recipe should still dispatch the sharded fast runner:\n%s", command)
			}
			wantJobAssignment := " LOCAL_TEST_JOBS=" + tt.wantJobs + " CMD_GC_PROCESS_TOTAL="
			if !strings.Contains(command, wantJobAssignment) {
				t.Fatalf("test-fast-parallel job count should be %s:\n%s", tt.wantJobs, command)
			}
			for _, key := range []string{
				"GC_PUSH_GATE_NO_CAP",
				"PUSH_GATE_MAX_CONCURRENT",
				"PUSH_GATE_MAX_WAIT_SECONDS",
				"PUSH_GATE_POLL_SECONDS",
			} {
				wantForwarding := key + `="${` + key + `-}"`
				if !strings.Contains(command, wantForwarding) {
					t.Fatalf("test-fast-parallel should forward %s through TEST_ENV:\n%s", key, command)
				}
			}
			if strings.Contains(command, "PUSH_GATE_UNRELATED_SENTINEL") {
				t.Fatalf("test-fast-parallel must keep unrelated ambient variables out of TEST_ENV:\n%s", command)
			}
		})
	}
}

func localTestCgroupEnv(t *testing.T, version, limit, current string) []string {
	t.Helper()
	root := t.TempDir()
	cgroupRoot := filepath.Join(root, "cgroup")
	procCgroup := filepath.Join(root, "proc-self-cgroup")
	meminfo := filepath.Join(root, "meminfo")
	writeTestFile(t, meminfo, "MemAvailable: 67108864 kB\n")

	var controllerRoot, procLine, limitFile, currentFile string
	switch version {
	case "v2":
		controllerRoot = cgroupRoot
		procLine = "0::/parent/child\n"
		limitFile = "memory.max"
		currentFile = "memory.current"
	case "v1":
		controllerRoot = filepath.Join(cgroupRoot, "memory")
		procLine = "5:memory:/parent/child\n"
		limitFile = "memory.limit_in_bytes"
		currentFile = "memory.usage_in_bytes"
	case "hybrid":
		controllerRoot = filepath.Join(cgroupRoot, "memory")
		procLine = "0::/unified/child\n5:memory:/parent/child\n"
		limitFile = "memory.limit_in_bytes"
		currentFile = "memory.usage_in_bytes"
	default:
		t.Fatalf("unsupported cgroup fixture version %q", version)
	}

	writeTestFile(t, procCgroup, procLine)
	if err := os.MkdirAll(filepath.Join(controllerRoot, "parent", "child"), 0o755); err != nil {
		t.Fatalf("create nested cgroup fixture: %v", err)
	}
	writeTestFile(t, filepath.Join(controllerRoot, "parent", limitFile), limit+"\n")
	writeTestFile(t, filepath.Join(controllerRoot, "parent", currentFile), current+"\n")

	return []string{
		"GC_TEST_LOCAL_MEMINFO=" + meminfo,
		"GC_TEST_LOCAL_PROC_CGROUP=" + procCgroup,
		"GC_TEST_LOCAL_CGROUP_ROOT=" + cgroupRoot,
	}
}

func TestPrePushUsesCanonicalMachineAwareConcurrency(t *testing.T) {
	repoRoot := repoRoot(t)
	script, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "pre-push"))
	if err != nil {
		t.Fatalf("read pre-push hook: %v", err)
	}
	content := string(script)
	if strings.Contains(content, `LOCAL_TEST_JOBS="${LOCAL_TEST_JOBS:-3}"`) {
		t.Fatal("pre-push hook must not replace the canonical machine-aware default with a fixed three-job cap")
	}
	if !strings.Contains(content, `exec "$repo_root/.githooks/lib/push-suite.sh"`) {
		t.Fatal("pre-push hook must delegate the push-time suite to .githooks/lib/push-suite.sh")
	}
	suite, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "lib", "push-suite.sh"))
	if err != nil {
		t.Fatalf("read push-suite.sh: %v", err)
	}
	if strings.Contains(string(suite), "LOCAL_TEST_JOBS") {
		t.Fatal("push-suite.sh must not shadow the canonical machine-aware job count")
	}
	if !strings.Contains(string(suite), "run_suite make test-fast-parallel") {
		t.Fatal("push-suite.sh's go fallback must continue delegating the unchanged fast-suite inventory to make test-fast-parallel, through run_suite")
	}
	for _, bare := range []string{"exec make", "exec bazel"} {
		if strings.Contains(string(suite), bare) {
			t.Fatalf("push-suite.sh must not %q: run_suite has to see a 141 (SIGPIPE) to fail it closed", bare)
		}
	}
	for _, path := range []string{"Makefile", filepath.Join("scripts", "test-local-parallel")} {
		content, err := os.ReadFile(filepath.Join(repoRoot, path))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if !strings.Contains(string(content), "scripts/test-local-job-count") {
			t.Fatalf("%s must use the canonical machine-aware job detector", path)
		}
	}
}

func TestPreCommitRegeneratesDashboardClientOnSpecChange(t *testing.T) {
	repoRoot := repoRoot(t)
	script, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "pre-commit"))
	if err != nil {
		t.Fatalf("read pre-commit hook: %v", err)
	}
	content := string(script)

	npmBlockStart := strings.Index(content, "if command -v npm")
	if npmBlockStart < 0 {
		t.Fatal("pre-commit hook must guard dashboard regeneration on npm availability")
	}
	npmBlock := content[npmBlockStart:]

	genClientIdx := strings.Index(npmBlock, "npm run generate:client")
	if genClientIdx < 0 {
		t.Fatal("pre-commit hook must run 'npm run generate:client' when internal/api/openapi.json changes — " +
			"make dashboard-check only builds and typechecks against whatever client is already on disk, it never " +
			"regenerates it (that's make dashboard-ci's job, which the hook never calls). A spec-only commit " +
			"currently ships a stale generated TS client (see PR #4627, #4607)")
	}

	dashboardCheckIdx := strings.Index(npmBlock, "make dashboard-check")
	if dashboardCheckIdx < 0 {
		t.Fatal("pre-commit hook must still run make dashboard-check dashboard-smoke")
	}
	if genClientIdx > dashboardCheckIdx {
		t.Fatal("pre-commit hook must regenerate the dashboard client BEFORE typecheck/build, so a client that " +
			"doesn't match the new spec fails typecheck immediately instead of silently building against stale types")
	}

	clientAddNeedle := "git add internal/api/dashboardspa/web/shared/src/generated/gc-supervisor-client"
	genClientAddIdx := strings.Index(npmBlock, clientAddNeedle)
	if genClientAddIdx < 0 {
		t.Fatal("pre-commit hook must stage the regenerated dashboard client so a spec-only commit includes it")
	}
	if genClientAddIdx < genClientIdx {
		t.Fatal("pre-commit hook must stage the generated client after regenerating it, not before")
	}

	if strings.Contains(content, "regenerate the TS types, typecheck, and rebuild") {
		t.Fatal("pre-commit hook's dashboard block comment must not claim it regenerates the TS types unless it " +
			"actually calls npm run generate:client")
	}

	if !strings.Contains(content, `echo "warning: npm not on PATH`) {
		t.Fatal("pre-commit hook must still warn and no-op cleanly when npm is not on PATH")
	}
}

// TestPreCommitStagesEveryFileGenschemaWrites pins the hook's staged list to
// cmd/genschema's own output list. genschema rewrites every file it names, so a
// file the hook regenerates but never stages leaves the worktree dirty after a
// "successful" hooked commit, and make check-schema and CI's preflight-generated
// job then fail on git diff --exit-code docs/reference/ (ga-35kaho: a new Agent
// field changed pack-schema.{json,txt}, which the hook did not stage).
func TestPreCommitStagesEveryFileGenschemaWrites(t *testing.T) {
	repoRoot := repoRoot(t)

	src, err := os.ReadFile(filepath.Join(repoRoot, "cmd", "genschema", "main.go"))
	if err != nil {
		t.Fatalf("read genschema main.go: %v", err)
	}
	listStart := strings.Index(string(src), "files := []string{")
	if listStart < 0 {
		t.Fatal("cmd/genschema/main.go no longer has a `files := []string{` output list; update this test to read the new one")
	}
	list := string(src)[listStart:]
	listEnd := strings.Index(list, "\n\t}")
	if listEnd < 0 {
		t.Fatal("cmd/genschema's files list is not closed by a tab-indented `}`; update this test to read it")
	}
	list = list[:listEnd]
	var outputs []string
	for _, line := range strings.Split(list, "\n") {
		line = strings.Trim(strings.TrimSpace(line), `",`)
		if strings.HasPrefix(line, "docs/") {
			outputs = append(outputs, line)
		}
	}
	if len(outputs) == 0 {
		t.Fatal("found no docs/ outputs in cmd/genschema's files list")
	}

	hook, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "pre-commit"))
	if err != nil {
		t.Fatalf("read pre-commit hook: %v", err)
	}
	content := string(hook)
	genIdx := strings.Index(content, "go run ./cmd/genschema")
	if genIdx < 0 {
		t.Fatal("pre-commit hook must run go run ./cmd/genschema")
	}
	// The `git add` line that follows the genschema run.
	rest := content[genIdx:]
	addIdx := strings.Index(rest, "git add ")
	if addIdx < 0 {
		t.Fatal("pre-commit hook must stage genschema's outputs after running it")
	}
	addLine := rest[addIdx:]
	if nl := strings.Index(addLine, "\n"); nl >= 0 {
		addLine = addLine[:nl]
	}
	for _, out := range outputs {
		if !strings.Contains(addLine, out) {
			t.Errorf("pre-commit hook regenerates %s via cmd/genschema but does not stage it; its `git add` after genschema is %q", out, addLine)
		}
	}
}

func TestPreCommitReachesDashboardBlockWhenOnlySpecFileStaged(t *testing.T) {
	repoRoot := repoRoot(t)
	hookPath := filepath.Join(repoRoot, ".githooks", "pre-commit")

	tmpRepo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmpRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	specPath := filepath.Join(tmpRepo, "internal", "api", "openapi.json")
	clientPath := filepath.Join(tmpRepo, "internal", "api", "dashboardspa", "web", "shared", "src", "generated", "gc-supervisor-client")
	distPath := filepath.Join(tmpRepo, "internal", "api", "dashboardspa", "dist", "placeholder")

	// The hook resolves its beads chain relative to `git rev-parse
	// --show-toplevel`, which is this temp repo — install the real forwarder
	// there rather than re-implementing it.
	chain, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "lib", "beads-chain.sh"))
	if err != nil {
		t.Fatalf("read beads-chain.sh: %v", err)
	}
	chainPath := filepath.Join(tmpRepo, ".githooks", "lib", "beads-chain.sh")
	if err := os.MkdirAll(filepath.Dir(chainPath), 0o755); err != nil {
		t.Fatalf("mkdir .githooks/lib: %v", err)
	}
	writeExecutable(t, chainPath, string(chain))

	runGit("init")
	writeTestFile(t, specPath, "{}\n")
	writeTestFile(t, clientPath, "placeholder\n")
	writeTestFile(t, distPath, "placeholder\n")
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	// Stage ONLY a change to openapi.json -- no .go, web-src, or doc files
	// are staged, matching the reviewer's criterion-2 repro scenario.
	writeTestFile(t, specPath, `{"changed":true}`+"\n")
	runGit("add", "internal/api/openapi.json")

	binDir := t.TempDir()
	npmLog := filepath.Join(binDir, "npm.log")
	writeExecutable(t, filepath.Join(binDir, "npm"), `#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "`+npmLog+`"
exit 0
`)
	// Stub make: this test verifies the control-flow reaches the dashboard
	// block at all (the reviewer's criterion-2 gap), not the real
	// dashboard-check/dashboard-smoke targets, which need the full repo.
	writeExecutable(t, filepath.Join(binDir, "make"), `#!/usr/bin/env bash
exit 0
`)
	// Stub bd so the chained beads pre-commit hook is a no-op here; this test
	// is about the repo hook's own control flow.
	writeExecutable(t, filepath.Join(binDir, "bd"), `#!/usr/bin/env bash
exit 0
`)

	cmd := exec.Command("bash", hookPath)
	cmd.Dir = tmpRepo
	cmd.Env = []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pre-commit hook failed: %v\n%s", err, out)
	}

	logContent, readErr := os.ReadFile(npmLog)
	if readErr != nil {
		t.Fatalf("pre-commit hook exited early and never invoked npm when only internal/api/openapi.json was "+
			"staged -- the go/web/docs early guard must not skip a spec-only commit (hook output: %s)", out)
	}
	if !strings.Contains(string(logContent), "generate:client") {
		t.Fatalf("pre-commit hook must run 'npm run generate:client' when only internal/api/openapi.json is "+
			"staged, got npm invocations:\n%s", logContent)
	}
}

func TestPreCommitFailsClosedWhenSpecStagedButNpmAbsent(t *testing.T) {
	repoRoot := repoRoot(t)
	hookPath := filepath.Join(repoRoot, ".githooks", "pre-commit")

	tmpRepo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmpRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	specPath := filepath.Join(tmpRepo, "internal", "api", "openapi.json")

	// pre-commit resolves beads-chain relative to this temp repo's toplevel.
	installBeadsChainForTempRepo(t, repoRoot, tmpRepo)

	runGit("init")
	writeTestFile(t, specPath, "{}\n")
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	// Stage ONLY a change to openapi.json -- same repro shape as
	// TestPreCommitReachesDashboardBlockWhenOnlySpecFileStaged, but this
	// time npm itself is unreachable on PATH.
	writeTestFile(t, specPath, `{"changed":true}`+"\n")
	runGit("add", "internal/api/openapi.json")

	cmd := exec.Command("bash", hookPath)
	cmd.Dir = tmpRepo
	cmd.Env = []string{
		"PATH=" + restrictedPathWithoutNpm(t, nil),
		"HOME=" + t.TempDir(),
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("pre-commit hook must fail when internal/api/openapi.json is staged and npm is not on PATH "+
			"-- the generated TS client can't be regenerated, so the commit would silently ship a stale "+
			"client with no enforcement until CI runs. Hook exited 0, output:\n%s", out)
	}
	if !strings.Contains(string(out), "npm ci") || !strings.Contains(string(out), "generate:client") {
		t.Fatalf("pre-commit hook's npm-absent+spec-staged failure must name the exact recovery command "+
			"(cd internal/api/dashboardspa/web && npm ci && npm run generate:client), got:\n%s", out)
	}
}

func TestPreCommitFailsClosedWhenGoBlockStagesSpecAsSideEffectAndNpmAbsent(t *testing.T) {
	repoRoot := repoRoot(t)
	hookPath := filepath.Join(repoRoot, ".githooks", "pre-commit")

	tmpRepo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmpRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	goFilePath := filepath.Join(tmpRepo, "main.go")
	specPath := filepath.Join(tmpRepo, "internal", "api", "openapi.json")
	formatStagedGoPath := filepath.Join(tmpRepo, "scripts", "precommit-format-staged-go")
	// Every path the Go block unconditionally `git add`s after each
	// generation step must already exist on disk, or that `git add` fails
	// closed under `set -euo pipefail` before the hook ever reaches the
	// npm-absent branch this test targets.
	generatedPaths := []string{
		specPath,
		filepath.Join(tmpRepo, "docs", "reference", "schema", "openapi.json"),
		filepath.Join(tmpRepo, "docs", "reference", "schema", "openapi.txt"),
		filepath.Join(tmpRepo, "internal", "api", "genclient", "client_gen.go"),
		filepath.Join(tmpRepo, "docs", "reference", "schema", "city-schema.json"),
		filepath.Join(tmpRepo, "docs", "reference", "schema", "city-schema.txt"),
		filepath.Join(tmpRepo, "docs", "reference", "schema", "pack-schema.json"),
		filepath.Join(tmpRepo, "docs", "reference", "schema", "pack-schema.txt"),
		filepath.Join(tmpRepo, "docs", "reference", "config.md"),
		filepath.Join(tmpRepo, "docs", "reference", "cli.md"),
	}

	// pre-commit resolves beads-chain relative to this temp repo's toplevel.
	installBeadsChainForTempRepo(t, repoRoot, tmpRepo)

	runGit("init")
	writeTestFile(t, goFilePath, "package main\n\nfunc main() {}\n")
	for _, p := range generatedPaths {
		writeTestFile(t, p, "{}\n")
	}
	if err := os.MkdirAll(filepath.Dir(formatStagedGoPath), 0o755); err != nil {
		t.Fatalf("create parent for %s: %v", formatStagedGoPath, err)
	}
	// The hook pipes the staged file list into this script under
	// `set -o pipefail`. Like the real script, the stub must read its stdin
	// to EOF: one that exits without reading races the hook's printf, which
	// dies of SIGPIPE whenever the stub exits first, and bash exits 141
	// without printing anything (the silent CI flake on loaded runners).
	writeExecutable(t, formatStagedGoPath, drainStdinStub)
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	// Stage ONLY a .go file -- internal/api/openapi.json is untouched by the
	// user's own `git add`. The hook's own Go block (staged_go_files branch)
	// regenerates and stages openapi.json as a SIDE EFFECT via
	// `go run ./cmd/genspec`, which is exactly the #4627/#4607 staleness
	// trap the npm-present branch re-reads for (fresh spec_changed) but
	// which the npm-absent fail-closed branch used to miss (ga-jg89a5): it
	// checked a snapshot taken before the hook ran at all, so it never saw
	// the spec this commit was actually about to ship.
	writeTestFile(t, goFilePath, "package main\n\nfunc main() { println(1) }\n")
	runGit("add", "main.go")

	goStub := `#!/usr/bin/env bash
set -euo pipefail
if [ "$1" = "run" ] && [ "$2" = "./cmd/genspec" ]; then
  printf '{"changed":true}\n' > internal/api/openapi.json
fi
exit 0
`

	cmd := exec.Command("bash", hookPath)
	cmd.Dir = tmpRepo
	cmd.Env = []string{
		"PATH=" + restrictedPathWithoutNpm(t, map[string]string{
			"make": "#!/usr/bin/env bash\nexit 0\n",
			// Stands in for format/lint/genspec/genclient/genschema/vet.
			// Only `run ./cmd/genspec` has an observable side effect
			// (rewriting internal/api/openapi.json, which the hook's own
			// `git add` then stages), matching what the real cmd/genspec
			// does against a live Huma API -- the rest of the Go block is
			// exercised for control-flow only.
			"go": goStub,
		}),
		"HOME=" + t.TempDir(),
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("pre-commit hook must fail when its own Go block stages internal/api/openapi.json as a side "+
			"effect (go run ./cmd/genspec, triggered by staging a .go file) and npm is not on PATH -- the "+
			"generated TS client can't be regenerated, so the commit would silently ship a stale client with "+
			"no enforcement until CI runs. Hook exited 0, output:\n%s", out)
	}
	if !strings.Contains(string(out), "npm ci") || !strings.Contains(string(out), "generate:client") {
		t.Fatalf("pre-commit hook's npm-absent+spec-staged-as-side-effect failure must name the exact "+
			"recovery command (cd internal/api/dashboardspa/web && npm ci && npm run generate:client), got:\n%s", out)
	}
}

func TestPreCommitWarnsOnlyWhenNpmAbsentAndSpecNotStaged(t *testing.T) {
	repoRoot := repoRoot(t)
	hookPath := filepath.Join(repoRoot, ".githooks", "pre-commit")

	tmpRepo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmpRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	docPath := filepath.Join(tmpRepo, "README.md")

	// pre-commit resolves beads-chain relative to this temp repo's toplevel.
	installBeadsChainForTempRepo(t, repoRoot, tmpRepo)

	runGit("init")
	writeTestFile(t, docPath, "hello\n")
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	// Stage a docs-only change -- internal/api/openapi.json is untouched,
	// so npm's absence must stay a warning, not a hard failure. staged_docs
	// being non-empty also exercises `make check-docs`, so stub `make` as a
	// no-op; the fixture repo has none of the real doc-lint machinery.
	writeTestFile(t, docPath, "hello again\n")
	runGit("add", "README.md")

	cmd := exec.Command("bash", hookPath)
	cmd.Dir = tmpRepo
	cmd.Env = []string{
		"PATH=" + restrictedPathWithoutNpm(t, map[string]string{
			"make": "#!/usr/bin/env bash\nexit 0\n",
		}),
		"HOME=" + t.TempDir(),
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pre-commit hook must still succeed (warn-only) when npm is absent and "+
			"internal/api/openapi.json is NOT staged -- contributors without Node tooling must not be "+
			"blocked on unrelated commits, got exit error: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "npm not on PATH") {
		t.Fatalf("pre-commit hook should still warn when npm is absent, got:\n%s", out)
	}
}

// drainStdinStub is the stub scripts/precommit-format-staged-go the npm-absent
// fixtures install. It reads its stdin to EOF with the external `cat`, so every
// tool it names must resolve on restrictedPathWithoutNpm's PATH.
const drainStdinStub = "#!/usr/bin/env bash\ncat >/dev/null\nexit 0\n"

// TestRestrictedPathWithoutNpmProvidesToolsTheDrainStubUses pins the PATH the
// npm-absent fixtures run under. When `cat` is missing there, the stub fails
// with 127 without reading stdin, exits at once, and the hook's printf (under
// `set -o pipefail`) dies of SIGPIPE: the flake drainStdinStub exists to stop.
// The PATH must still lack npm, or the fixtures would not be npm-absent.
func TestRestrictedPathWithoutNpmProvidesToolsTheDrainStubUses(t *testing.T) {
	binDir := restrictedPathWithoutNpm(t, nil)
	for _, tool := range []string{"cat"} {
		if _, err := os.Stat(filepath.Join(binDir, tool)); err != nil {
			t.Errorf("restrictedPathWithoutNpm has no %q, but drainStdinStub runs it: the stub fails "+
				"with 127 without reading stdin and the hook's printf can die of SIGPIPE: %v", tool, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(binDir, "npm")); err == nil {
		t.Errorf("restrictedPathWithoutNpm provides npm, so the npm-absent fixtures are not npm-absent")
	}
}

// restrictedPathWithoutNpm builds a PATH containing only symlinks to the
// real bash and git (plus any provided stub scripts), guaranteeing npm is
// unreachable regardless of what's installed on the test host -- falling
// back to the ambient PATH would make these tests flaky on any machine
// that actually has npm installed.
//
// A no-op `bd` stub is always installed so the beads-chain pre-commit
// forwarder does not fail closed when the ambient PATH has no `bd` (or has
// a real one that would try to talk to a database).
func restrictedPathWithoutNpm(t *testing.T, stubs map[string]string) string {
	t.Helper()
	binDir := t.TempDir()
	// sh+env are required for beads-chain.sh's `#!/usr/bin/env sh` shebang
	// under a restricted PATH (env is absolute in the shebang, but then looks
	// up `sh` on PATH). timeout is optional; without it the chain still runs.
	// cat is required by drainStdinStub.
	for _, name := range []string{"bash", "sh", "env", "git", "xargs", "cat"} {
		realPath, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("resolve real %s on test host PATH: %v", name, err)
		}
		if err := os.Symlink(realPath, filepath.Join(binDir, name)); err != nil {
			t.Fatalf("symlink %s: %v", name, err)
		}
	}
	if stubs == nil {
		stubs = map[string]string{}
	}
	if _, ok := stubs["bd"]; !ok {
		stubs["bd"] = "#!/usr/bin/env bash\nexit 0\n"
	}
	for name, script := range stubs {
		writeExecutable(t, filepath.Join(binDir, name), script)
	}
	return binDir
}

// installBeadsChainForTempRepo copies the real beads-chain forwarder into a
// fixture repo. The real pre-commit hook resolves the chain via
// `git rev-parse --show-toplevel`, which is the temp repo, so the fixture
// must ship the lib dependency rather than re-implementing it.
func installBeadsChainForTempRepo(t *testing.T, repoRoot, tmpRepo string) {
	t.Helper()
	chain, err := os.ReadFile(filepath.Join(repoRoot, ".githooks", "lib", "beads-chain.sh"))
	if err != nil {
		t.Fatalf("read beads-chain.sh: %v", err)
	}
	chainPath := filepath.Join(tmpRepo, ".githooks", "lib", "beads-chain.sh")
	if err := os.MkdirAll(filepath.Dir(chainPath), 0o755); err != nil {
		t.Fatalf("mkdir .githooks/lib: %v", err)
	}
	writeExecutable(t, chainPath, string(chain))
	installLocalRuntimeProbe(t, repoRoot, tmpRepo, "ok", "")
}

func TestNativeDoltliteBeadsTargetRunsTaggedSuite(t *testing.T) {
	repoRoot := repoRoot(t)
	makefile, err := os.ReadFile(filepath.Join(repoRoot, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	if err := validateNativeDoltliteMakefile(string(makefile)); err != nil {
		t.Fatalf("test-native-doltlite-beads recipe: %v", err)
	}

	cmd := exec.Command("make", "-n", "test-native-doltlite-beads")
	cmd.Dir = repoRoot
	// The Makefile's Linux CGO fallback probes the host's cc and ICU headers
	// at parse time and prints a line when it fires; off, the dry run is the
	// recipe alone on any host.
	cmd.Env = append(os.Environ(), "SYS_USR_CGO_FALLBACK=0")
	// The recipe is on stdout. stderr carries parse-time noise such as the
	// Makefile's $(shell go env ...) printing "go: downloading go1.x" on a
	// fresh remote worker, which is not a command.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("make -n test-native-doltlite-beads failed: %v\n%s%s", err, out, stderr.Bytes())
	}
	command := string(out)
	if err := validateNativeDoltliteDryRun(command); err != nil {
		t.Fatalf("make -n test-native-doltlite-beads output: %v", err)
	}
	for _, want := range []string{
		"CGO_ENABLED=0",
		"-tags gascity_native_beads",
		"-run '^TestDoltlite'",
		"./internal/beads",
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("test-native-doltlite-beads recipe missing %q:\n%s", want, command)
		}
	}
	for _, banned := range []string{
		"CGO_ENABLED=1",
		"cgo,gascity_native_beads",
	} {
		if strings.Contains(command, banned) {
			t.Fatalf("test-native-doltlite-beads recipe must not contain %q (doltlite store now uses pure-Go modernc):\n%s", banned, command)
		}
	}
	assertNativeDoltliteBeadsSelectionMatchesTaggedOwners(t, repoRoot)
}

func TestLocalParallelAllowlistIncludesObservableEnv(t *testing.T) {
	repoRoot := repoRoot(t)
	script, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "test-local-parallel"))
	if err != nil {
		t.Fatalf("read test-local-parallel: %v", err)
	}
	content := string(script)
	for _, key := range []string{"OBSERVABLE_TEST_LOG", "OBSERVABLE_FAILURE_LINES"} {
		if !strings.Contains(content, key+"=") {
			t.Fatalf("test-local-parallel job env should pass through %s", key)
		}
	}
	for _, key := range []string{"GC_CITY", "GC_HOME", "GC_SESSION_ID"} {
		if strings.Contains(content, key+"=") {
			t.Fatalf("test-local-parallel job env must not pass through live session env %s", key)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	if root := bazeltest.OverrideRoot(); root != "" {
		return root
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Dir(wd)
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write executable %s: %v", path, err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create parent for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
