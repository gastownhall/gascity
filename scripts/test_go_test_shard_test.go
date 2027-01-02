package scripts_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

type goTestShardFixture struct {
	repoRoot        string
	binDir          string
	homeDir         string
	tmpDir          string
	productArgsFile string
	productEnvFile  string
	allTestArgsFile string
	probeFile       string
	// listFile, when written, replaces the fake `go test -list` output.
	listFile string
	// eventsFile, when written, replaces the fake `go test -json` events.
	eventsFile string
}

func newGoTestShardFixture(t *testing.T) goTestShardFixture {
	t.Helper()
	return newGoTestShardFixtureWithExit(t, 23)
}

func newGoTestShardFixtureWithExit(t *testing.T, productExit int) goTestShardFixture {
	t.Helper()

	repoRoot := repoRoot(t)
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	for _, dir := range []string{binDir, filepath.Join(tmpDir, "gotmp")} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	productArgsFile := filepath.Join(tmpDir, "product-args")
	productEnvFile := filepath.Join(tmpDir, "product-env")
	allTestArgsFile := filepath.Join(tmpDir, "all-test-args")
	probeFile := filepath.Join(tmpDir, "metadata-probes")
	listFile := filepath.Join(tmpDir, "test-list")
	eventsFile := filepath.Join(tmpDir, "test-events")
	fakeGo := fmt.Sprintf(`#!/bin/sh
set -eu
case "${1:-}" in
  env)
    case "${2:-}" in
      GOPATH) printf '%%s\n' %q ;;
      GOCACHE) printf '%%s\n' %q ;;
      GOMODCACHE) printf '%%s\n' %q ;;
      GOTMPDIR) printf '%%s\n' %q ;;
      GOROOT) printf '%%s\n' %q ;;
      *) exit 99 ;;
    esac
    ;;
  list)
    [ "${2:-}" = "-m" ] || exit 99
    printf 'go-list-module\n' >> %q
    printf '%%s\n' 'github.com/gastownhall/gascity'
    ;;
  test)
    printf '%%s\n' "$@" >> %q
    is_list=0
    is_json=0
    run_regex=''
    cover_profile=''
    previous=''
    for arg in "$@"; do
      [ "$arg" != "-list" ] || is_list=1
      [ "$arg" != "-json" ] || is_json=1
      [ "$previous" != "-run" ] || run_regex="$arg"
      [ "$previous" != "-coverprofile" ] || cover_profile="$arg"
      previous="$arg"
    done
    if [ "$is_list" = 1 ]; then
      if [ -f %q ]; then
        cat %q
        exit 0
      fi
      printf '%%s\n' TestAlpha TestBeta TestGamma 'ok  github.com/gastownhall/gascity/example  0.001s'
      exit 0
    fi
    printf '%%s\n' "$@" >> %q
    env | LC_ALL=C sort >> %q
    if [ "$is_json" = 1 ] && [ -f %q ]; then
      cat %q
    elif [ "$is_json" = 1 ]; then
      case "$run_regex" in
        *TestNoEvents*) ;;
        *)
          printf '%%s\n' \
            '{"Action":"run","Package":"github.com/gastownhall/gascity/example","Test":"TestAlpha"}' \
            '{"Action":"fail","Package":"github.com/gastownhall/gascity/example","Test":"TestAlpha","Elapsed":0.25}' \
            '{"Action":"run","Package":"github.com/gastownhall/gascity/example","Test":"TestGamma"}' \
            '{"Action":"pass","Package":"github.com/gastownhall/gascity/example","Test":"TestGamma","Elapsed":0.125}' \
            '{"Action":"fail","Package":"github.com/gastownhall/gascity/example","Elapsed":0.3}'
          ;;
      esac
    fi
    # One block per test the -run regex selects, so a merged profile shows
    # which runs it holds.
    if [ -n "$cover_profile" ]; then
      case "$run_regex" in
        *TestNoCover*) ;;
        *)
          printf 'mode: set\n' > "$cover_profile"
          printf '%%s\n' "$run_regex" | sed -e 's/^\^(//' -e 's/)\$$//' | tr '|' '\n' |
            while IFS= read -r name; do
              printf 'github.com/gastownhall/gascity/example/%%s.go:1.1,2.2 1 1\n' "$name"
            done >> "$cover_profile"
          ;;
      esac
    fi
    case "$run_regex" in
      *TestChunkFail*) exit 7 ;;
    esac
    exit %d
    ;;
  *) exit 99 ;;
esac
`, filepath.Join(tmpDir, "gopath"), filepath.Join(tmpDir, "gocache"), filepath.Join(tmpDir, "gomodcache"), filepath.Join(tmpDir, "gotmp"), filepath.Join(tmpDir, "goroot"), probeFile, allTestArgsFile, listFile, listFile, productArgsFile, productEnvFile, eventsFile, eventsFile, productExit)
	if err := os.WriteFile(filepath.Join(binDir, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatalf("write fake go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "uname"), []byte("#!/bin/sh\n[ \"$#\" -eq 0 ] || exit 99\nprintf 'Linux\\n'\n"), 0o755); err != nil {
		t.Fatalf("write fake uname: %v", err)
	}
	fakeGetconf := fmt.Sprintf("#!/bin/sh\n[ \"${1:-}\" = '_NPROCESSORS_ONLN' ] || exit 99\nprintf 'getconf\\n' >> %q\nprintf '16\\n'\n", probeFile)
	if err := os.WriteFile(filepath.Join(binDir, "getconf"), []byte(fakeGetconf), 0o755); err != nil {
		t.Fatalf("write fake getconf: %v", err)
	}

	return goTestShardFixture{
		repoRoot:        repoRoot,
		binDir:          binDir,
		homeDir:         filepath.Join(tmpDir, "home"),
		tmpDir:          tmpDir,
		productArgsFile: productArgsFile,
		productEnvFile:  productEnvFile,
		allTestArgsFile: allTestArgsFile,
		probeFile:       probeFile,
		listFile:        listFile,
		eventsFile:      eventsFile,
	}
}

func (f goTestShardFixture) command(extraEnv ...string) *exec.Cmd {
	return f.commandForShard("1", "2", extraEnv...)
}

func (f goTestShardFixture) commandForShard(shardIndex, shardTotal string, extraEnv ...string) *exec.Cmd {
	return f.commandForShardWithBash("", shardIndex, shardTotal, extraEnv...)
}

func (f goTestShardFixture) commandForShardWithBash(bashPath, shardIndex, shardTotal string, extraEnv ...string) *exec.Cmd {
	cmd := goTestShardCommand(f.repoRoot, "./example", shardIndex, shardTotal)
	if bashPath != "" {
		cmd = shardTestCommand(
			bashPath,
			filepath.Join(f.repoRoot, "scripts", "test-go-test-shard"),
			"./example",
			shardIndex,
			shardTotal,
		)
	}
	cmd.Dir = f.repoRoot
	cmd.Env = append([]string{
		"PATH=" + f.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + f.homeDir,
		"SHELL=/bin/sh",
		"TMPDIR=" + f.tmpDir,
		"GO_TEST_TIMEOUT=1m",
		"GC_TEST_NO_SLICE=1",
		"SYS_USR_CGO_FALLBACK=0",
	}, extraEnv...)
	return cmd
}

// assertSeededGitConfig checks the runner pinned GIT_CONFIG_GLOBAL to the
// seeded per-user config (scripts/test-gitconfig-path) rather than pinning the
// exact path: the helper's name embeds uid and a repo hash, so the contract
// here is containment in the fixture TMPDIR plus a real, writable file.
func (f goTestShardFixture) assertSeededGitConfig(t *testing.T, env map[string]string) {
	t.Helper()
	gitConfig := env["GIT_CONFIG_GLOBAL"]
	if gitConfig == "" {
		t.Fatalf("direct product environment lacks GIT_CONFIG_GLOBAL:\n%#v", env)
	}
	if !strings.HasPrefix(gitConfig, f.tmpDir+string(os.PathSeparator)) {
		t.Errorf("GIT_CONFIG_GLOBAL %q escapes the fixture TMPDIR %q", gitConfig, f.tmpDir)
	}
	if info, err := os.Stat(gitConfig); err != nil {
		t.Errorf("GIT_CONFIG_GLOBAL %q does not exist: %v", gitConfig, err)
	} else if info.Mode().Perm()&0o200 == 0 {
		t.Errorf("GIT_CONFIG_GLOBAL %q is not writable (mode %v)", gitConfig, info.Mode())
	}
}

func writeGoTestManifest(t *testing.T, dir string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, "tests.manifest")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write test manifest: %v", err)
	}
	return path
}

func goTestShardCommand(repoRoot string, args ...string) *exec.Cmd {
	return shardTestCommand(filepath.Join(repoRoot, "scripts", "test-go-test-shard"), args...)
}

func shardTestCommand(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

func runShardCommand(t *testing.T, cmd *exec.Cmd) (int, []byte) {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, out
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run test-go-test-shard: %v\n%s", err, out)
	}
	return exitErr.ExitCode(), out
}

func readFixtureFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func fixtureEnvironment(t *testing.T, data string) map[string]string {
	t.Helper()
	environment := make(map[string]string)
	for _, entry := range strings.Split(strings.TrimSpace(data), "\n") {
		name, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed environment entry %q", entry)
		}
		environment[name] = value
	}
	for _, shellOwned := range []string{"PWD", "SHLVL", "_"} {
		delete(environment, shellOwned)
	}
	return environment
}

func TestProviderOverridesAndSuiteContractsCrossMakeIsolation(t *testing.T) {
	t.Parallel()

	acceptanceFlags := map[string]string{"-tags": "acceptance_a"}
	bdstoreFlags := map[string]string{
		"-tags": "integration",
		"-run":  "^(TestBdStoreConformance|TestBdStoreDeleteBatchOrphansExternalDependents|TestBdStoreMailWispInsert|TestPinnedBdStoreCommandRunnerReportsSilentFallback|TestPinnedBdStoreCommandRunnerUsesExactEnvironmentAndKeepsStdoutJSON)$",
	}
	tests := []struct {
		name         string
		target       string
		envName      string
		provider     string
		exitCode     int
		wantFlags    map[string]string
		wantPackages []string
	}{
		{name: "acceptance sqlite", target: "test-acceptance-go", envName: "GC_ACCEPTANCE_BEADS_PROVIDER", provider: "sqlite", exitCode: 23, wantFlags: acceptanceFlags, wantPackages: []string{"./test/acceptance/..."}},
		{name: "acceptance file", target: "test-acceptance-go", envName: "GC_ACCEPTANCE_BEADS_PROVIDER", provider: "file", exitCode: 37, wantFlags: acceptanceFlags, wantPackages: []string{"./test/acceptance/..."}},
		{name: "acceptance default", target: "test-acceptance-go", envName: "GC_ACCEPTANCE_BEADS_PROVIDER", exitCode: 23, wantFlags: acceptanceFlags, wantPackages: []string{"./test/acceptance/..."}},
		{name: "integration sqlite", target: "test-integration-bdstore", envName: "GC_BEADS", provider: "sqlite", exitCode: 37, wantFlags: bdstoreFlags, wantPackages: []string{"./test/integration"}},
		{name: "integration file", target: "test-integration-bdstore", envName: "GC_BEADS", provider: "file", exitCode: 23, wantFlags: bdstoreFlags, wantPackages: []string{"./test/integration"}},
		{name: "integration default", target: "test-integration-bdstore", envName: "GC_BEADS", exitCode: 37, wantFlags: bdstoreFlags, wantPackages: []string{"./test/integration"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newGoTestShardFixtureWithExit(t, tt.exitCode)
			cmd := exec.Command("make", "--no-print-directory", "--silent", tt.target)
			cmd.Dir = fixture.repoRoot
			cmd.Env = []string{
				"PATH=" + fixture.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"HOME=" + fixture.homeDir,
				"SHELL=/bin/sh",
				"LANG=C.UTF-8",
				"TMPDIR=" + fixture.tmpDir,
				"GC_TEST_NO_SLICE=1",
				"SYS_USR_CGO_FALLBACK=0",
				"GOFLAGS=-run=^$",
				"GOENV=/host/goenv",
				"GOWORK=/host/go.work",
				"GC_CITY=host-city",
				"GC_HOME=/host/gc",
				"GC_DOLT_PORT=13306",
				"BEADS_DOLT_SERVER_PORT=13307",
			}
			if tt.provider != "" {
				cmd.Env = append(cmd.Env, tt.envName+"="+tt.provider)
			}

			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), fmt.Sprintf("Error %d", tt.exitCode)) {
				t.Fatalf("make %s did not preserve fake go exit %d: %v\n%s", tt.target, tt.exitCode, err, output)
			}
			captured := fixtureEnvironment(t, readFixtureFile(t, fixture.productEnvFile))
			if got := captured[tt.envName]; got != tt.provider {
				t.Fatalf("make %s passed %s=%q to go, want %q", tt.target, tt.envName, got, tt.provider)
			}
			for _, name := range []string{"GC_CITY", "GC_HOME", "GC_DOLT_PORT", "BEADS_DOLT_SERVER_PORT"} {
				if value, ok := captured[name]; ok {
					t.Errorf("make %s leaked host %s=%q to go", tt.target, name, value)
				}
			}
			for name, want := range map[string]string{"GOFLAGS": "", "GOENV": "off", "GOWORK": "off"} {
				if got := captured[name]; got != want {
					t.Errorf("make %s passed %s=%q, want deterministic %q", tt.target, name, got, want)
				}
			}
			wantFastUnit := ""
			if tt.target == "test-integration-bdstore" {
				wantFastUnit = "0"
			}
			if got := captured["GC_FAST_UNIT"]; got != wantFastUnit {
				t.Errorf("make %s passed GC_FAST_UNIT=%q, want %q", tt.target, got, wantFastUnit)
			}

			productArgs := readFixtureFile(t, fixture.productArgsFile)
			if allArgs := readFixtureFile(t, fixture.allTestArgsFile); allArgs != productArgs {
				t.Fatalf("make %s ran unapproved go test discovery/decoy calls:\n%s", tt.target, allArgs)
			}
			assertGoTestInvocation(t, productArgs, tt.wantFlags, tt.wantPackages)
		})
	}
}

func assertGoTestInvocation(t *testing.T, raw string, wantFlags map[string]string, wantPackages []string) {
	t.Helper()

	args := strings.Split(strings.TrimSpace(raw), "\n")
	if len(args) == 0 || args[0] != "test" {
		t.Fatalf("go arguments = %v, want one go test invocation", args)
	}
	gotFlags := make(map[string]string, len(wantFlags))
	var gotPackages []string
	for i := 1; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			gotPackages = append(gotPackages, args[i])
			continue
		}

		flag, value, joined := strings.Cut(args[i], "=")
		if flag != "-tags" && flag != "-timeout" && flag != "-run" {
			t.Fatalf("go arguments contain unsupported flag %q: %v", flag, args)
		}
		if _, duplicate := gotFlags[flag]; duplicate {
			t.Fatalf("go arguments repeat %q: %v", flag, args)
		}
		if !joined {
			i++
			if i == len(args) {
				t.Fatalf("go argument %q has no value: %v", flag, args)
			}
			value = args[i]
		}
		gotFlags[flag] = value
	}
	if timeout := gotFlags["-timeout"]; timeout == "" {
		t.Fatalf("go invocation has no explicit timeout: %v", args)
	}
	delete(gotFlags, "-timeout")
	if !maps.Equal(gotFlags, wantFlags) || !slices.Equal(gotPackages, wantPackages) {
		t.Fatalf("go invocation flags/packages = %v / %v, want %v / %v", gotFlags, gotPackages, wantFlags, wantPackages)
	}
}

// privateGotmpdirPattern is the shape of a runner's private GOTMPDIR:
// gc-gotmp-<creator PID>-<mktemp suffix>.
var privateGotmpdirPattern = regexp.MustCompile(`^gc-gotmp-[0-9]+-[A-Za-z0-9]+$`)

// assertPrivateGotmpdir checks that the product ran with a private GOTMPDIR
// directly under base, and that the runner removed it on the way out.
func assertPrivateGotmpdir(t *testing.T, got, base string) {
	t.Helper()
	if filepath.Dir(got) != base || !privateGotmpdirPattern.MatchString(filepath.Base(got)) {
		t.Fatalf("product GOTMPDIR = %q, want a private gc-gotmp-<pid>-<random> dir directly under %s", got, base)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("private GOTMPDIR %s survived the run (stat err=%v): go's WORK dirs leak with it", got, err)
	}
}

func TestGoTestShardWithoutTimingPreservesDirectProductContract(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	cmd := fixture.command(
		"GO_TEST_TIMING_NAME=ignored-control",
		"GO_TEST_TIMING_VARIANT=ignored-control",
		"GO_TEST_RUNNER_LABEL=ignored-control",
		"GITHUB_SHA=ignored-control",
		"RUNNER_OS=ignored-control",
		"SHOULD_NOT_LEAK=ignored-control",
	)
	status, output := runShardCommand(t, cmd)
	if status != 23 {
		t.Fatalf("shard exit = %d, want product exit 23\n%s", status, output)
	}

	wantArgs := "test\n-timeout\n1m\n./example\n-run\n^(TestAlpha|TestGamma)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("direct product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
	wantEnv := map[string]string{
		"PATH": fixture.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME": fixture.homeDir, "USER": "", "LOGNAME": "", "SHELL": "/bin/sh",
		"GIT_CONFIG_NOSYSTEM": "1",
		"LANG":                "C.UTF-8", "TMPDIR": fixture.tmpDir, "XDG_RUNTIME_DIR": "",
		"GOPATH": filepath.Join(fixture.tmpDir, "gopath"), "GOCACHE": filepath.Join(fixture.tmpDir, "gocache"),
		"GOMODCACHE": filepath.Join(fixture.tmpDir, "gomodcache"), "GOROOT": filepath.Join(fixture.tmpDir, "goroot"),
		"GOENV": "", "GOFLAGS": "", "GO111MODULE": "",
		"GOEXPERIMENT": "", "GOPROXY": "", "GOPRIVATE": "", "GONOPROXY": "", "GONOSUMDB": "",
		"GOSUMDB": "", "GOINSECURE": "", "GOVCS": "", "GOWORK": "", "GC_FAST_UNIT": "0",
		"CGO_CPPFLAGS": "", "CGO_LDFLAGS": "", "GC_TEST_SHARD_INDEX": "1", "GC_TEST_SHARD_TOTAL": "2",
	}
	got := fixtureEnvironment(t, readFixtureFile(t, fixture.productEnvFile))
	fixture.assertSeededGitConfig(t, got)
	delete(got, "GIT_CONFIG_GLOBAL")
	// The product builds under the shard's private dir inside the caller's
	// GOTMPDIR, and that dir is gone once the shard exits.
	assertPrivateGotmpdir(t, got["GOTMPDIR"], filepath.Join(fixture.tmpDir, "gotmp"))
	delete(got, "GOTMPDIR")
	if !maps.Equal(got, wantEnv) {
		t.Fatalf("direct product environment = %#v, want %#v", got, wantEnv)
	}
	if probes, err := os.ReadFile(fixture.probeFile); err == nil {
		t.Fatalf("timing-disabled shard ran metadata probes:\n%s", probes)
	} else if !os.IsNotExist(err) {
		t.Fatalf("inspect timing-disabled metadata probes: %v", err)
	}
}

func TestGoTestShardManifestSkipsDiscoveryAndPreservesModuloSelection(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	manifest := writeGoTestManifest(t, fixture.tmpDir,
		"# Source-checked fixture inventory.",
		"",
		"TestAlpha",
		"TestBeta",
		"TestGamma",
		"TestDelta",
		"TestEpsilon",
	)
	status, output := runShardCommand(t, fixture.commandForShard("2", "3", "GO_TEST_MANIFEST="+manifest))
	if status != 23 {
		t.Fatalf("manifest shard exit = %d, want product exit 23\n%s", status, output)
	}

	wantArgs := "test\n-timeout\n1m\n./example\n-run\n^(TestBeta|TestEpsilon)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("manifest product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
	if allArgs := readFixtureFile(t, fixture.allTestArgsFile); allArgs != wantArgs {
		t.Fatalf("manifest mode ran discovery or extra go test invocations:\n%s\nwant exactly one final invocation:\n%s", allArgs, wantArgs)
	}
}

func TestGoTestShardManifestFailsClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		manifest  func(*testing.T, goTestShardFixture) string
		wantError string
	}{
		{
			name: "unreadable",
			manifest: func(_ *testing.T, fixture goTestShardFixture) string {
				return filepath.Join(fixture.tmpDir, "missing.manifest")
			},
			wantError: "go test manifest is not readable",
		},
		{
			name: "empty",
			manifest: func(t *testing.T, fixture goTestShardFixture) string {
				return writeGoTestManifest(t, fixture.tmpDir, "# comments are not entries", "")
			},
			wantError: "go test manifest contains no tests",
		},
		{
			name: "invalid regex syntax",
			manifest: func(t *testing.T, fixture goTestShardFixture) string {
				return writeGoTestManifest(t, fixture.tmpDir, "TestAlpha|TestBeta")
			},
			wantError: "invalid go test manifest entry",
		},
		{
			name: "malformed whitespace",
			manifest: func(t *testing.T, fixture goTestShardFixture) string {
				return writeGoTestManifest(t, fixture.tmpDir, "Test Alpha")
			},
			wantError: "invalid go test manifest entry",
		},
		{
			name: "duplicate",
			manifest: func(t *testing.T, fixture goTestShardFixture) string {
				return writeGoTestManifest(t, fixture.tmpDir, "TestAlpha", "TestAlpha")
			},
			wantError: "duplicate go test manifest entry: TestAlpha",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fixture := newGoTestShardFixtureWithExit(t, 0)
			manifest := tt.manifest(t, fixture)
			status, output := runShardCommand(t, fixture.command("GO_TEST_MANIFEST="+manifest))
			if status == 0 {
				t.Fatalf("invalid manifest unexpectedly succeeded:\n%s", output)
			}
			if !strings.Contains(string(output), tt.wantError) {
				t.Fatalf("manifest error output:\n%s\nwant substring %q", output, tt.wantError)
			}
			if allArgs, err := os.ReadFile(fixture.allTestArgsFile); err == nil {
				t.Fatalf("invalid manifest invoked go test:\n%s", allArgs)
			} else if !os.IsNotExist(err) {
				t.Fatalf("inspect invalid-manifest go test calls: %v", err)
			}
		})
	}
}

func TestGoTestShardManifestRejectsNULBytesBeforeInvokingGo(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := filepath.Join(fixture.tmpDir, "nul.manifest")
	if err := os.WriteFile(manifest, []byte("TestAl\x00pha\n"), 0o644); err != nil {
		t.Fatalf("write NUL manifest: %v", err)
	}

	status, output := runShardCommand(t, fixture.command("GO_TEST_MANIFEST="+manifest))
	if status == 0 {
		t.Fatalf("NUL manifest unexpectedly succeeded:\n%s", output)
	}
	if !strings.Contains(string(output), "NUL bytes or could not be validated") {
		t.Fatalf("NUL manifest error output:\n%s\nwant NUL/malformed diagnostic", output)
	}
	if allArgs, err := os.ReadFile(fixture.allTestArgsFile); err == nil {
		t.Fatalf("NUL manifest invoked go test:\n%s", allArgs)
	} else if !os.IsNotExist(err) {
		t.Fatalf("inspect NUL-manifest go test calls: %v", err)
	}
}

func TestGoTestShardManifestAcceptsFirstEntryWithBash32Nounset(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	manifest := writeGoTestManifest(t, fixture.tmpDir, "TestAlpha")
	bashPath := findBash32(t)
	if bashPath == "" {
		assertManifestDuplicateScanGuardsEmptyArray(t, filepath.Join(fixture.repoRoot, "scripts", "test-go-test-shard"))
	}

	cmd := fixture.commandForShardWithBash(bashPath, "1", "1", "GO_TEST_MANIFEST="+manifest)
	status, output := runShardCommand(t, cmd)
	if status != 23 {
		t.Fatalf("single-entry manifest shard exit = %d, want product exit 23 (bash=%q)\n%s", status, bashPath, output)
	}
	wantArgs := "test\n-timeout\n1m\n./example\n-run\n^(TestAlpha)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("single-entry manifest product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
	if allArgs := readFixtureFile(t, fixture.allTestArgsFile); allArgs != wantArgs {
		t.Fatalf("single-entry manifest ran discovery or extra go test invocations:\n%s", allArgs)
	}
}

func findBash32(t *testing.T) string {
	t.Helper()
	candidates := []string{os.Getenv("BASH32"), "bash3.2", "bash-3.2", "bash"}
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		if _, duplicate := seen[path]; duplicate {
			continue
		}
		seen[path] = struct{}{}
		output, err := shardTestCommand(path, "--version").CombinedOutput()
		if err == nil && strings.Contains(string(output), "version 3.2") {
			return path
		}
	}
	return ""
}

func assertManifestDuplicateScanGuardsEmptyArray(t *testing.T, scriptPath string) {
	t.Helper()
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read test-go-test-shard source: %v", err)
	}
	source := string(content)
	if count := strings.Count(source, `for existing in "${tests[@]}"; do`); count != 1 {
		t.Fatalf("manifest duplicate scans = %d, want exactly one", count)
	}
	countIndex := strings.Index(source, "manifest_test_count=0")
	guardIndex := strings.Index(source, "if (( manifest_test_count > 0 )); then")
	loopIndex := strings.Index(source, `for existing in "${tests[@]}"; do`)
	appendIndex := strings.Index(source, `tests+=("$line")`)
	incrementIndex := strings.Index(source, "manifest_test_count=$((manifest_test_count + 1))")
	guardEnd := -1
	if loopIndex >= 0 {
		if relative := strings.Index(source[loopIndex:], "\n    fi\n"); relative >= 0 {
			guardEnd = loopIndex + relative
		}
	}
	if countIndex < 0 || countIndex >= guardIndex || guardIndex >= loopIndex || loopIndex >= guardEnd || guardEnd >= appendIndex || appendIndex >= incrementIndex {
		t.Fatalf("manifest duplicate scan is not structurally guarded before the first array append")
	}
}

func TestGoTestShardTimingUsesObservableMetadataWithoutChangingProductStatus(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	timingDir := filepath.Join(fixture.tmpDir, "timing artifacts")
	if err := os.Mkdir(timingDir, 0o755); err != nil {
		t.Fatalf("create timing directory: %v", err)
	}
	timingFile := filepath.Join(timingDir, "shard timing.json")
	cmd := fixture.command(
		"GO_TEST_TIMING_FILE="+timingFile,
		"GO_TEST_TIMING_NAME=cmd-gc-process-1-of-2",
		"GO_TEST_TIMING_VARIANT=linux-default",
		"GO_TEST_RUNNER_LABEL=blacksmith-32vcpu",
		"GO_TEST_RUNNER_CPU_COUNT=32",
		"GITHUB_SHA=abc123",
		"GITHUB_WORKFLOW=CI",
		"GITHUB_RUN_ID=77",
		"GITHUB_RUN_ATTEMPT=2",
		"GITHUB_JOB=cmd-gc-process",
		"RUNNER_NAME=runner-9",
		"RUNNER_OS=Linux",
		"RUNNER_ARCH=X64",
		"OBSERVABLE_VARIANT=must-not-leak",
	)
	status, output := runShardCommand(t, cmd)
	if status != 23 {
		t.Fatalf("shard exit = %d, want product exit 23\n%s", status, output)
	}

	wantArgs := "test\n-json\n-timeout\n1m\n./example\n-run\n^(TestAlpha|TestGamma)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("observable product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
	productEnv := readFixtureFile(t, fixture.productEnvFile)
	if !strings.Contains(productEnv, "GC_TEST_NO_SLICE=1\n") {
		t.Fatalf("observable wrapper lost explicit slice opt-out:\n%s", productEnv)
	}
	for _, forbidden := range []string{
		"GO_TEST_TIMING_", "GO_TEST_RUNNER_", "GITHUB_", "RUNNER_", "OBSERVABLE_",
	} {
		for _, entry := range strings.Split(productEnv, "\n") {
			if strings.HasPrefix(entry, forbidden) {
				t.Errorf("observable product environment leaked %q via %q", forbidden, entry)
			}
		}
	}

	data, err := os.ReadFile(timingFile)
	if err != nil {
		t.Fatalf("read timing artifact: %v\n%s", err, output)
	}
	var artifact observableTimingArtifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("decode timing artifact: %v\n%s", err, data)
	}
	if artifact.ShardID != "cmd-gc-process-1-of-2" || artifact.Variant != "linux-default" {
		t.Fatalf("timing identity = shard %q variant %q", artifact.ShardID, artifact.Variant)
	}
	if artifact.CommitSHA != "abc123" || artifact.Workflow != "CI" || artifact.RunID != "77" || artifact.RunAttempt != "2" || artifact.Job != "cmd-gc-process" {
		t.Fatalf("timing run metadata = %+v", artifact)
	}
	wantRunner := (observableTimingRunner{Label: "blacksmith-32vcpu", Name: "runner-9", OS: "Linux", Arch: "X64", CPUCount: 32})
	if artifact.Runner != wantRunner {
		t.Fatalf("timing runner = %+v, want %+v", artifact.Runner, wantRunner)
	}
	wantUnits := []observableTimingUnit{
		{
			UnitID: "example:TestAlpha", Kind: "test", Package: "github.com/gastownhall/gascity/example",
			Test: "TestAlpha", Outcome: "fail", DurationSeconds: 0.25,
		},
		{
			UnitID: "example:TestGamma", Kind: "test", Package: "github.com/gastownhall/gascity/example",
			Test: "TestGamma", Outcome: "pass", DurationSeconds: 0.125,
		},
	}
	found := make(map[string]bool, len(wantUnits))
	for _, unit := range artifact.Units {
		if unit.Test == "TestBeta" {
			t.Fatalf("timing artifact included unselected test: %+v", artifact.Units)
		}
		for _, want := range wantUnits {
			if unit == want {
				found[want.Test] = true
			}
		}
	}
	for _, want := range wantUnits {
		if !found[want.Test] {
			t.Errorf("timing units do not contain %+v: %+v", want, artifact.Units)
		}
	}
	if got := readFixtureFile(t, fixture.probeFile); got != "go-list-module\n" {
		t.Fatalf("timing metadata probes = %q, want only module discovery", got)
	}
}

func TestGoTestShardTimingDefaultsMetadataFromSelectedShard(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	timingFile := filepath.Join(fixture.tmpDir, "timing.json")
	status, output := runShardCommand(t, fixture.command("GO_TEST_TIMING_FILE="+timingFile))
	if status != 23 {
		t.Fatalf("shard exit = %d, want product exit 23\n%s", status, output)
	}

	data, err := os.ReadFile(timingFile)
	if err != nil {
		t.Fatalf("read timing artifact: %v\n%s", err, output)
	}
	var artifact observableTimingArtifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("decode timing artifact: %v\n%s", err, data)
	}
	if artifact.ShardID != "example-shard-1-of-2" || artifact.Variant != "default" {
		t.Fatalf("default timing identity = shard %q variant %q", artifact.ShardID, artifact.Variant)
	}
	if artifact.CommitSHA != "" || artifact.Workflow != "" || artifact.RunID != "" || artifact.RunAttempt != "" || artifact.Job != "" {
		t.Fatalf("default timing run metadata = %+v", artifact)
	}
	wantRunner := (observableTimingRunner{CPUCount: 16})
	if artifact.Runner != wantRunner {
		t.Fatalf("default timing runner = %+v, want %+v", artifact.Runner, wantRunner)
	}
	if got := readFixtureFile(t, fixture.probeFile); got != "getconf\ngo-list-module\n" {
		t.Fatalf("default timing metadata probes = %q", got)
	}
}

func TestGoTestShardTimingArtifactFailureIsAdvisory(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	timingFile := filepath.Join(fixture.tmpDir, "missing", "timing.json")
	status, output := runShardCommand(t, fixture.command(
		"GO_TEST_TIMING_FILE="+timingFile,
		"GO_TEST_RUNNER_CPU_COUNT=8",
	))
	if status != 23 {
		t.Fatalf("shard exit = %d, want product exit 23\n%s", status, output)
	}
	if _, err := os.Stat(timingFile); !os.IsNotExist(err) {
		t.Fatalf("unwritable timing path produced an artifact: err=%v", err)
	}
	if !strings.Contains(string(output), "timing directory does not exist") {
		t.Fatalf("shard did not report advisory timing failure:\n%s", output)
	}
	wantArgs := "test\n-json\n-timeout\n1m\n./example\n-run\n^(TestAlpha|TestGamma)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("advisory failure changed product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
}

func TestGoTestShardPreservesAcceptanceAuthEnv(t *testing.T) {
	repoRoot := filepath.Dir(t.TempDir())
	if root := bazeltest.OverrideRoot(); root != "" {
		repoRoot = root // bazel runfiles trees are partial; the shard needs the module graph
	} else if wd, err := os.Getwd(); err == nil {
		repoRoot = filepath.Dir(wd)
	}

	cmd := exec.Command(
		filepath.Join(repoRoot, "scripts", "test-go-test-shard"),
		"./scripts/testdata/test-go-test-shard/env_required",
		"1",
		"1",
	)
	cmd.Dir = repoRoot
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"TMPDIR=" + t.TempDir(),
		"GO_TEST_TIMEOUT=1m",
		"ANTHROPIC_AUTH_TOKEN=synthetic-token",
		// Isolated HOME redirects GOMODCACHE into t.TempDir(); a toolchain
		// download there defeats TempDir cleanup (read-only module files).
		// Keep it in a shared cache instead.
		"GOMODCACHE=" + filepath.Join(os.TempDir(), "gc-shard-test-gomodcache"),
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("test-go-test-shard failed: %v\n%s", err, out)
	}
}

func TestGoTestShardRunsWithoutPreservedProviderEnv(t *testing.T) {
	repoRoot := filepath.Dir(t.TempDir())
	if root := bazeltest.OverrideRoot(); root != "" {
		repoRoot = root // bazel runfiles trees are partial; the shard needs the module graph
	} else if wd, err := os.Getwd(); err == nil {
		repoRoot = filepath.Dir(wd)
	}

	cmd := goTestShardCommand(
		repoRoot,
		"./scripts/testdata/test-go-test-shard/no_extra_env",
		"1",
		"1",
	)
	cmd.Dir = repoRoot
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"TMPDIR=" + t.TempDir(),
		"GO_TEST_TIMEOUT=1m",
		// Keep toolchain downloads out of the isolated HOME; its read-only
		// module files would defeat t.TempDir cleanup.
		"GOMODCACHE=" + filepath.Join(os.TempDir(), "gc-shard-test-gomodcache"),
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("test-go-test-shard failed without preserved provider env: %v\n%s", err, out)
	}
}

// productRunRegexes returns the -run argument of every product invocation the
// fake go recorded, in invocation order.
func productRunRegexes(t *testing.T, raw string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	var regexes []string
	for i, line := range lines {
		if line == "-run" && i+1 < len(lines) {
			regexes = append(regexes, lines[i+1])
		}
	}
	return regexes
}

// runRegexNames splits an anchored "^(A|B|...)$" -run argument back into its
// test names.
func runRegexNames(t *testing.T, regex string) []string {
	t.Helper()
	if !strings.HasPrefix(regex, "^(") || !strings.HasSuffix(regex, ")$") {
		t.Fatalf("-run argument %q is not an anchored alternation", regex)
	}
	return strings.Split(strings.TrimSuffix(strings.TrimPrefix(regex, "^("), ")$"), "|")
}

func TestGoTestShardChunksRunRegexUnderArgumentLimit(t *testing.T) {
	t.Parallel()

	// Linux's MAX_ARG_STRLEN bounds every argv string, NUL included.
	const maxArgStrlen = 128 * 1024
	// A cmd/gc-sized shard: one in six of these names is 3,000 tests whose
	// single joined regex (~160 KB) exceeds Linux's 128 KiB MAX_ARG_STRLEN,
	// the exec failure behind ga-f4ovjm.47.
	const shardTotal = 6
	var all []string
	for i := range 18000 {
		all = append(all, fmt.Sprintf("TestSyntheticCommandBehaviorWithADescriptiveName%05d", i))
	}
	var want []string
	for i, name := range all {
		if i%shardTotal == 0 {
			want = append(want, name)
		}
	}
	if joined := len("^(" + strings.Join(want, "|") + ")$"); joined <= maxArgStrlen {
		t.Fatalf("fixture regex is only %d bytes; it must exceed the 128 KiB argument limit", joined)
	}

	fixture := newGoTestShardFixtureWithExit(t, 0)
	if err := os.WriteFile(fixture.listFile, []byte(strings.Join(all, "\n")+"\nok  \texample\t0.1s\n"), 0o644); err != nil {
		t.Fatalf("write test list: %v", err)
	}
	status, output := runShardCommand(t, fixture.commandForShard("1", fmt.Sprint(shardTotal)))
	if status != 0 {
		t.Fatalf("shard exit = %d, want 0\n%.4000s", status, output)
	}

	regexes := productRunRegexes(t, readFixtureFile(t, fixture.productArgsFile))
	if len(regexes) < 2 {
		t.Fatalf("shard ran %d go test invocations, want the selection split into several chunks", len(regexes))
	}
	var got []string
	for i, regex := range regexes {
		// go test hands the regex to the test binary as "-test.run=<regex>".
		if size := len("-test.run=") + len(regex) + 1; size > maxArgStrlen {
			t.Errorf("chunk %d reaches the test binary as a %d-byte argument, over the %d-byte MAX_ARG_STRLEN", i+1, size, maxArgStrlen)
		}
		got = append(got, runRegexNames(t, regex)...)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("chunks ran %d names, want each of the %d selected names exactly once in order", len(got), len(want))
	}
	if !strings.Contains(string(output), fmt.Sprintf("chunk %d of %d", len(regexes), len(regexes))) {
		t.Fatalf("shard output does not label its chunks:\n%.4000s", output)
	}
}

func TestGoTestShardChunkFailureFailsShardAfterRunningEveryChunk(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := writeGoTestManifest(t, fixture.tmpDir, "TestAlpha", "TestChunkFail", "TestGamma")
	// "^(TestChunkFail)$" is the longest single-name regex at 17 bytes, so a
	// 17-byte budget gives every name its own chunk.
	status, output := runShardCommand(t, fixture.commandForShard("1", "1",
		"GO_TEST_MANIFEST="+manifest, "GO_TEST_RUN_REGEX_MAX_BYTES=17"))
	if status != 7 {
		t.Fatalf("shard exit = %d, want the failing chunk's exit 7\n%s", status, output)
	}
	want := []string{"^(TestAlpha)$", "^(TestChunkFail)$", "^(TestGamma)$"}
	if got := productRunRegexes(t, readFixtureFile(t, fixture.productArgsFile)); !slices.Equal(got, want) {
		t.Fatalf("chunk -run arguments = %q, want %q", got, want)
	}
	if !strings.Contains(string(output), "chunk 2 of 3: FAIL status=7") {
		t.Fatalf("shard output does not name the failing chunk:\n%s", output)
	}
}

func TestGoTestShardRejectsInvalidRunRegexBudget(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	status, output := runShardCommand(t, fixture.command("GO_TEST_RUN_REGEX_MAX_BYTES=0"))
	if status != 1 || !strings.Contains(string(output), "GO_TEST_RUN_REGEX_MAX_BYTES must be a positive integer") {
		t.Fatalf("invalid budget: exit %d\n%s", status, output)
	}
	if _, err := os.Stat(fixture.productArgsFile); !os.IsNotExist(err) {
		t.Fatalf("invalid budget still invoked the product run: err=%v", err)
	}
}

func TestGoTestShardChunkedTimingMergesIntoRequestedArtifact(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixture(t)
	timingFile := filepath.Join(fixture.tmpDir, "timing.json")
	// A 13-byte budget fits "^(TestAlpha)$" alone, splitting the shard's two
	// selected tests into two observable runs.
	status, output := runShardCommand(t, fixture.command(
		"GO_TEST_TIMING_FILE="+timingFile,
		"GO_TEST_TIMING_NAME=cmd-gc-process-1-of-2",
		"GO_TEST_RUN_REGEX_MAX_BYTES=13",
	))
	if status != 23 {
		t.Fatalf("shard exit = %d, want product exit 23\n%s", status, output)
	}
	want := []string{"^(TestAlpha)$", "^(TestGamma)$"}
	if got := productRunRegexes(t, readFixtureFile(t, fixture.productArgsFile)); !slices.Equal(got, want) {
		t.Fatalf("chunk -run arguments = %q, want %q", got, want)
	}

	data, err := os.ReadFile(timingFile)
	if err != nil {
		t.Fatalf("read merged timing artifact: %v\n%s", err, output)
	}
	var artifact observableTimingArtifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("decode merged timing artifact: %v\n%s", err, data)
	}
	if artifact.ShardID != "cmd-gc-process-1-of-2" {
		t.Fatalf("merged timing shard id = %q", artifact.ShardID)
	}
	// The fake go emits the same three terminal events per run, so the merge
	// must carry both runs' units.
	if len(artifact.Units) != 6 {
		t.Fatalf("merged timing has %d units, want 6 (3 per chunk): %+v", len(artifact.Units), artifact.Units)
	}
	assertNoChunkArtifacts(t, timingFile)
}

// assertNoChunkArtifacts fails when a chunk's file outlived the shard beside
// the artifact it was merged into.
func assertNoChunkArtifacts(t *testing.T, artifact string) {
	t.Helper()
	leftovers, err := filepath.Glob(artifact + ".*")
	if err != nil {
		t.Fatalf("glob chunk artifacts: %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("chunk artifacts were not cleaned up: %v", leftovers)
	}
}

func TestGoTestShardSingleChunkCoverageWritesRequestedProfile(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	coverProfile := filepath.Join(fixture.tmpDir, "coverage.txt")
	status, output := runShardCommand(t, fixture.command("GO_TEST_COVERPROFILE="+coverProfile))
	if status != 0 {
		t.Fatalf("shard exit = %d, want 0\n%s", status, output)
	}

	wantArgs := "test\n-timeout\n1m\n-coverpkg=./...\n-coverprofile\n" + coverProfile + "\n./example\n-run\n^(TestAlpha|TestGamma)$\n"
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs {
		t.Fatalf("single-chunk coverage product argv:\n%s\nwant:\n%s", got, wantArgs)
	}
	wantProfile := "mode: set\n" +
		"github.com/gastownhall/gascity/example/TestAlpha.go:1.1,2.2 1 1\n" +
		"github.com/gastownhall/gascity/example/TestGamma.go:1.1,2.2 1 1\n"
	if got := readFixtureFile(t, coverProfile); got != wantProfile {
		t.Fatalf("coverage profile:\n%s\nwant:\n%s", got, wantProfile)
	}
}

func TestGoTestShardChunkedCoverageMergesEveryChunkIntoRequestedProfile(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := writeGoTestManifest(t, fixture.tmpDir, "TestAlpha", "TestBeta", "TestGamma")
	coverProfile := filepath.Join(fixture.tmpDir, "coverage.txt")
	if err := os.WriteFile(coverProfile, []byte("mode: set\ngithub.com/gastownhall/gascity/example/TestStale.go:1.1,2.2 1 1\n"), 0o644); err != nil {
		t.Fatalf("write stale coverage profile: %v", err)
	}
	// A 13-byte budget fits "^(TestAlpha)$" alone, so every name is a chunk.
	status, output := runShardCommand(t, fixture.commandForShard("1", "1",
		"GO_TEST_MANIFEST="+manifest,
		"GO_TEST_COVERPROFILE="+coverProfile,
		"GO_TEST_RUN_REGEX_MAX_BYTES=13",
	))
	if status != 0 {
		t.Fatalf("shard exit = %d, want 0\n%s", status, output)
	}

	// go test truncates its -coverprofile when it starts, so each chunk writes
	// its own while every chunk keeps the shared -coverpkg instrumentation.
	var wantArgs strings.Builder
	for i, name := range []string{"TestAlpha", "TestBeta", "TestGamma"} {
		fmt.Fprintf(&wantArgs, "test\n-timeout\n1m\n-coverpkg=./...\n-coverprofile\n%s.chunk-%d\n./example\n-run\n^(%s)$\n", coverProfile, i+1, name)
	}
	if got := readFixtureFile(t, fixture.productArgsFile); got != wantArgs.String() {
		t.Fatalf("chunked coverage product argv:\n%s\nwant:\n%s", got, wantArgs.String())
	}
	wantProfile := "mode: set\n" +
		"github.com/gastownhall/gascity/example/TestAlpha.go:1.1,2.2 1 1\n" +
		"github.com/gastownhall/gascity/example/TestBeta.go:1.1,2.2 1 1\n" +
		"github.com/gastownhall/gascity/example/TestGamma.go:1.1,2.2 1 1\n"
	if got := readFixtureFile(t, coverProfile); got != wantProfile {
		t.Fatalf("merged coverage profile:\n%s\nwant every chunk's blocks:\n%s", got, wantProfile)
	}
	assertNoChunkArtifacts(t, coverProfile)
}

func TestGoTestShardChunkedCoverageMergeFailureFailsShard(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := writeGoTestManifest(t, fixture.tmpDir, "TestAlpha", "TestNoCover")
	coverProfile := filepath.Join(fixture.tmpDir, "coverage.txt")
	if err := os.WriteFile(coverProfile, []byte("mode: set\ngithub.com/gastownhall/gascity/example/TestStale.go:1.1,2.2 1 1\n"), 0o644); err != nil {
		t.Fatalf("write stale coverage profile: %v", err)
	}
	// "^(TestNoCover)$" is 15 bytes, so each name is a chunk, and the fake go
	// writes no profile for the TestNoCover chunk.
	status, output := runShardCommand(t, fixture.commandForShard("1", "1",
		"GO_TEST_MANIFEST="+manifest,
		"GO_TEST_COVERPROFILE="+coverProfile,
		"GO_TEST_RUN_REGEX_MAX_BYTES=15",
	))
	if status != 1 {
		t.Fatalf("shard exit = %d, want 1 for an incomplete coverage profile\n%s", status, output)
	}
	if !strings.Contains(string(output), "could not merge 2 chunk coverage profiles into "+coverProfile) {
		t.Fatalf("shard output does not report the failed coverage merge:\n%s", output)
	}
	if _, err := os.Stat(coverProfile); !os.IsNotExist(err) {
		t.Fatalf("shard left a coverage profile it could not complete: err=%v", err)
	}
	assertNoChunkArtifacts(t, coverProfile)
}

func TestGoTestShardChunkedTimingRemovesStaleArtifactWhenMergeFails(t *testing.T) {
	t.Parallel()

	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := writeGoTestManifest(t, fixture.tmpDir, "TestAlpha", "TestNoEvents")
	timingFile := filepath.Join(fixture.tmpDir, "timing.json")
	if err := os.WriteFile(timingFile, []byte(`{"schema":1,"shard_id":"earlier-run","units":[]}`+"\n"), 0o644); err != nil {
		t.Fatalf("write stale timing artifact: %v", err)
	}
	// "^(TestNoEvents)$" is 16 bytes, so each name is a chunk, and the fake go
	// emits no test events, hence no timing artifact, for the TestNoEvents one.
	status, output := runShardCommand(t, fixture.commandForShard("1", "1",
		"GO_TEST_MANIFEST="+manifest,
		"GO_TEST_TIMING_FILE="+timingFile,
		"GO_TEST_RUN_REGEX_MAX_BYTES=16",
	))
	if status != 0 {
		t.Fatalf("shard exit = %d, want 0: timing is advisory\n%s", status, output)
	}
	if !strings.Contains(string(output), "could not merge 2 chunk timing artifacts into "+timingFile) {
		t.Fatalf("shard output does not report the failed timing merge:\n%s", output)
	}
	if data, err := os.ReadFile(timingFile); !os.IsNotExist(err) {
		t.Fatalf("an earlier run's timing artifact survived as this shard's: err=%v\n%s", err, data)
	}
	assertNoChunkArtifacts(t, timingFile)
}

// macCmdGCResultEvents is what a Mac cmd/gc run can report: a sub-second pass,
// a skipped parent with a skipped subtest, and a failed test.
var macCmdGCResultEvents = strings.Join([]string{
	`{"Action":"run","Package":"example/cmd/gc","Test":"TestAlpha"}`,
	`{"Action":"pass","Package":"example/cmd/gc","Test":"TestAlpha","Elapsed":0.01}`,
	`{"Action":"skip","Package":"example/cmd/gc","Test":"TestRefusal/refused_scope","Elapsed":0}`,
	`{"Action":"skip","Package":"example/cmd/gc","Test":"TestRefusal","Elapsed":0}`,
	`{"Action":"fail","Package":"example/cmd/gc","Test":"TestGamma","Elapsed":0.02}`,
	`{"Action":"fail","Package":"example/cmd/gc","Elapsed":0.3}`,
}, "\n") + "\n"

// TestMacCmdGCJobStepsRetainNamedResultsWithoutTiming runs each make recipe of
// the Mac cmd/gc job with that step's own env from mac-regression.yml and, as
// the job does, no timing file (ga-8g2huu6w). Every terminal result must reach
// the job log by name under the run's identity, and the product exit must
// survive.
func TestMacCmdGCJobStepsRetainNamedResultsWithoutTiming(t *testing.T) {
	t.Parallel()

	job := readCriticalPathWorkflow(t, "mac-regression.yml").Jobs["mac-cmd-gc-process"]
	for _, tc := range []struct {
		step, shardID string
		makeArgs      []string
	}{
		{
			step:    "Run cmd/gc process shard",
			shardID: "cmd/gc-shard-1-of-2",
			makeArgs: []string{
				"test-cmd-gc-process-shard", "CMD_GC_PROCESS_SHARD=1", "CMD_GC_PROCESS_TOTAL=2",
				"CMD_GC_PROCESS_COUNT=1", "CMD_GC_PROCESS_TIMEOUT=20m",
			},
		},
		{
			step:     "Run product metrics testhook profile",
			shardID:  "test-productmetrics-testhook",
			makeArgs: []string{"test-productmetrics-testhook"},
		},
	} {
		t.Run(tc.step, func(t *testing.T) {
			t.Parallel()

			index := slices.IndexFunc(job.Steps, func(s ciCriticalPathStep) bool { return s.Name == tc.step })
			if index < 0 {
				t.Fatalf("mac-cmd-gc-process has no step %q", tc.step)
			}
			step := job.Steps[index]
			if !strings.Contains(step.Run, "make "+tc.makeArgs[0]) {
				t.Fatalf("step %q no longer runs make %s:\n%s", tc.step, tc.makeArgs[0], step.Run)
			}
			fixture := newGoTestShardFixture(t)
			if err := os.WriteFile(fixture.eventsFile, []byte(macCmdGCResultEvents), 0o644); err != nil {
				t.Fatalf("write fake events: %v", err)
			}
			cmd := shardTestCommand("make", append([]string{"--no-print-directory", "--silent"}, tc.makeArgs...)...)
			cmd.Dir = fixture.repoRoot
			cmd.Env = []string{
				"PATH=" + fixture.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"HOME=" + fixture.homeDir,
				"SHELL=/bin/sh",
				"LANG=C.UTF-8",
				"TMPDIR=" + fixture.tmpDir,
				"GC_TEST_NO_SLICE=1",
				"SYS_USR_CGO_FALLBACK=0",
				"EXTRA_TEST_ENV=" + step.Env["EXTRA_TEST_ENV"],
				"GITHUB_RUN_ID=42",
				"GITHUB_RUN_ATTEMPT=3",
				"GITHUB_JOB=mac-cmd-gc-process",
			}

			raw, err := cmd.CombinedOutput()
			output := string(raw)
			if err == nil || !strings.Contains(output, "Error 23") {
				t.Fatalf("make %s did not preserve fake go exit 23: %v\n%s", tc.makeArgs[0], err, output)
			}
			identity := " run_id=42 run_attempt=3 job=mac-cmd-gc-process shard=" + tc.shardID + "\n"
			if !strings.Contains(output, "observable go test: identity: checkout_sha=") || !strings.Contains(output, identity) {
				t.Errorf("want an identity line ending %q:\n%s", identity, output)
			}
			for _, want := range []string{
				"observable go test: result: PASS example/cmd/gc TestAlpha\n",
				"observable go test: result: SKIP example/cmd/gc TestRefusal/refused_scope\n",
				"observable go test: result: SKIP example/cmd/gc TestRefusal\n",
				"observable go test: result: FAIL example/cmd/gc TestGamma\n",
				"observable go test: result: FAIL example/cmd/gc\n",
			} {
				if got := strings.Count(output, want); got != 1 {
					t.Errorf("want exactly one %q, got %d:\n%s", want, got, output)
				}
			}
			if strings.Contains(output, "result: PASS example/cmd/gc TestRefusal") {
				t.Errorf("a skipped test was reported as PASS:\n%s", output)
			}
		})
	}
}

// TestGoTestShardRetainedResultsKeepLogLinesShort runs a cmd/gc-sized -run
// regex through the retained-results path. `gh run view --log` silently stops
// at a line that long, so the echoed command must be cut while go test still
// receives every selected name (ga-5x4klfre).
func TestGoTestShardRetainedResultsKeepLogLinesShort(t *testing.T) {
	t.Parallel()

	const (
		minRegexBytes = 64 * 1024
		maxLineBytes  = 8192
	)
	var want []string
	for i := range 1500 {
		want = append(want, fmt.Sprintf("TestSyntheticCommandBehaviorWithADescriptiveName%05d", i))
	}
	fixture := newGoTestShardFixtureWithExit(t, 0)
	manifest := writeGoTestManifest(t, fixture.tmpDir, want...)
	status, raw := runShardCommand(t, fixture.commandForShard("1", "1",
		"GO_TEST_MANIFEST="+manifest, "GO_TEST_RETAIN_RESULTS=1"))
	output := string(raw)
	if status != 0 {
		t.Fatalf("shard exit = %d, want 0\n%.4000s", status, output)
	}

	regexes := productRunRegexes(t, readFixtureFile(t, fixture.productArgsFile))
	if len(regexes) != 1 {
		t.Fatalf("shard ran %d go test invocations, want 1", len(regexes))
	}
	if len(regexes[0]) <= minRegexBytes {
		t.Fatalf("fixture regex is only %d bytes; it must exceed %d", len(regexes[0]), minRegexBytes)
	}
	if got := runRegexNames(t, regexes[0]); !slices.Equal(got, want) {
		t.Fatalf("go test received %d names, want all %d in order", len(got), len(want))
	}

	for i, line := range strings.Split(output, "\n") {
		if len(line) > maxLineBytes {
			t.Errorf("output line %d is %d bytes, want at most %d: %.200s", i+1, len(line), maxLineBytes, line)
		}
	}
	for _, text := range []string{
		"[truncated, ",
		"observable go test: result: PASS github.com/gastownhall/gascity/example TestGamma",
	} {
		if !strings.Contains(output, text) {
			t.Errorf("output does not contain %q:\n%.4000s", text, output)
		}
	}
}
