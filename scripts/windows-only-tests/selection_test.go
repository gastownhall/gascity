package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Exercise the command entry point, including argument parsing, exit status,
// stdout and stderr, without launching Go or relying on the host's platform.
func invokeWindowsOnly(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func writeWindowsFixture(t *testing.T, root, name, body string) string {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func windowsFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	writeWindowsFixture(t, root, "go.mod", "module fixture.invalid/selection\n\ngo 1.25\n")
	writeWindowsFixture(t, root, "sample/base.go", "package sample\n")
	list := writeWindowsFixture(t, root, "test-windows-only.txt", "./sample\n")
	return root, list
}

func windowsTestFile(pkg, names string) string {
	var body strings.Builder
	fmt.Fprintf(&body, "package %s\nimport \"testing\"\n", pkg)
	for _, name := range strings.Fields(names) {
		fmt.Fprintf(&body, "func %s(t *testing.T) {}\n", name)
	}
	return body.String()
}

// The command's selection format is one package<TAB>anchored-regex line per
// package, in list order. This also makes empty-list output unambiguous.
func selectionProblems(output string, want map[string][]string) []string {
	var problems []string
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(output, "\n"), "\n") {
		if line == "" && len(want) == 0 {
			continue
		}
		pkg, expression, ok := strings.Cut(line, "\t")
		names, expected := want[pkg]
		if !ok || !expected || seen[pkg] {
			problems = append(problems, "unexpected, duplicate or malformed selection: "+line)
			continue
		}
		seen[pkg] = true
		names = slices.Clone(names)
		slices.Sort(names)
		escaped := make([]string, len(names))
		for i, name := range names {
			escaped[i] = regexp.QuoteMeta(name)
		}
		if expected := "^(" + strings.Join(escaped, "|") + ")$"; expression != expected {
			problems = append(problems, fmt.Sprintf("%s regex = %q, want %q", pkg, expression, expected))
		}
	}
	for pkg := range want {
		if !seen[pkg] {
			problems = append(problems, "missing package selection: "+pkg)
		}
	}
	return problems
}

func requireWindowsSelection(t *testing.T, root, list string, want map[string][]string) string {
	t.Helper()
	code, output, stderr := invokeWindowsOnly("select", "--root", root, "--list", list)
	if code != 0 {
		t.Fatalf("select exit=%d, stderr=%q; want a successful selection", code, stderr)
	}
	if stderr != "" {
		t.Errorf("successful selection stderr = %q, want empty", stderr)
	}
	for _, problem := range selectionProblems(output, want) {
		t.Error(problem)
	}
	return output
}

func TestWindowsOnlySelectionFollowsSuffixAndBuildLine(t *testing.T) {
	root, list := windowsFixture(t)
	files := map[string]string{
		"shared_test.go":                  windowsTestFile("sample", "TestShared"),
		"suffix_windows_test.go":          windowsTestFile("sample", "TestSuffix"),
		"constraint_test.go":              "//go:build windows\n\n" + windowsTestFile("sample", "TestConstraint"),
		"negated_test.go":                 "//go:build !windows\n\n" + windowsTestFile("sample", "TestNotWindows"),
		"host_linux_test.go":              windowsTestFile("sample", "TestLinux"),
		"tagged_windows_test.go":          "//go:build windows && integration\n\n" + windowsTestFile("sample", "TestTagged"),
		"external_windows_test.go":        windowsTestFile("sample_test", "TestExternal"),
		"otherarch_windows_arm64_test.go": windowsTestFile("sample", "TestARM64"),
		"cgo_windows_test.go":             "//go:build windows && cgo\n\n" + windowsTestFile("sample", "TestCGO"),
		"legacy_test.go":                  "// +build windows\n\n" + windowsTestFile("sample", "TestLegacy"),
		"unix_test.go":                    "//go:build unix\n\n" + windowsTestFile("sample", "TestUnix"),
	}
	for name, body := range files {
		writeWindowsFixture(t, root, "sample/"+name, body)
	}
	requireWindowsSelection(t, root, list, map[string][]string{
		"./sample": {"TestSuffix", "TestConstraint", "TestExternal", "TestLegacy"},
	})
}

func TestWindowsOnlySelectionRegistersWhatGoTestRegisters(t *testing.T) {
	root, list := windowsFixture(t)
	body := windowsTestFile("sample", "Test Test_x Test1 TestX TestΔ Testx Testé") + `
type receiver struct{}
func (receiver) TestMethod(t *testing.T) {}
func TestMain(m *testing.M) {}
func BenchmarkX(b *testing.B) {}
func FuzzX(f *testing.F) {}
func ExampleX() {}
var TestLiteral = func(t *testing.T) {}
func TestWrongParameter(x int) {}
func TestWrongArity(a, b *testing.T) {}
func TestWrongResult(t *testing.T) int { return 1 }
`
	writeWindowsFixture(t, root, "sample/names_windows_test.go", body)
	writeWindowsFixture(t, root, "sample/alias_windows_test.go", "package sample\nimport check \"testing\"\nfunc TestAlias(t *check.T) {}\n")
	requireWindowsSelection(t, root, list, map[string][]string{
		"./sample": {"Test", "Test_x", "Test1", "TestX", "TestΔ", "TestAlias"},
	})
}

func TestWindowsOnlySelectionEmitsADeterministicAnchoredRegex(t *testing.T) {
	root, list := windowsFixture(t)
	writeWindowsFixture(t, root, "sample/z_windows_test.go", windowsTestFile("sample", "TestZ TestAB"))
	writeWindowsFixture(t, root, "sample/a_windows_test.go", windowsTestFile("sample", "TestA"))
	writeWindowsFixture(t, root, "second/base.go", "package second\n")
	writeWindowsFixture(t, root, "second/native_windows_test.go", windowsTestFile("second", "TestOther"))
	writeWindowsFixture(t, root, "test-windows-only.txt", "./second\n./sample\n")
	want := map[string][]string{"./sample": {"TestA", "TestAB", "TestZ"}, "./second": {"TestOther"}}
	first := requireWindowsSelection(t, root, list, want)
	writeWindowsFixture(t, root, "test-windows-only.txt", "./second\r\n./sample\r\n")
	second := requireWindowsSelection(t, root, list, want)
	if first != second || first != "./second\t^(TestOther)$\n./sample\t^(TestA|TestAB|TestZ)$\n" {
		t.Fatalf("non-deterministic or unanchored selection: first=%q second=%q", first, second)
	}
	for _, line := range strings.Split(strings.TrimSpace(first), "\n") {
		_, expression, _ := strings.Cut(line, "\t")
		re := regexp.MustCompile(expression)
		if re.MatchString("TestAExtra") || re.MatchString("PrefixTestA") {
			t.Errorf("selection is not anchored: %q", expression)
		}
	}
}

func TestWindowsOnlySelectionRefusesABadList(t *testing.T) {
	for _, tc := range []struct {
		name, content, reason string
		missing, emptyOK      bool
	}{
		{name: "missing", missing: true, reason: "list"},
		{name: "no_dot_slash", content: "sample\n", reason: "line"},
		{name: "blank", content: "\n", reason: "line"},
		{name: "comment", content: "# sample\n", reason: "line"},
		{name: "trailing_comment", content: "./sample # comment\n", reason: "line"},
		{name: "wildcard", content: "./sample/...\n", reason: "line"},
		{name: "escape", content: "./../outside\n", reason: "line"},
		{name: "absolute", content: "/sample\n", reason: "line"},
		{name: "whitespace", content: " ./sample\n", reason: "line"},
		{name: "not_directory", content: "./sample/base.go\n", reason: "package"},
		{name: "not_package", content: "./empty\n", reason: "package"},
		{name: "missing_package", content: "./absent\n", reason: "package"},
		{name: "no_windows_tests", content: "./shared\n", reason: "Windows-only"},
		{name: "duplicate", content: "./sample\n./sample\n", reason: "duplicate"},
		{name: "empty", emptyOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, list := windowsFixture(t)
			writeWindowsFixture(t, root, "sample/native_windows_test.go", windowsTestFile("sample", "TestNative"))
			writeWindowsFixture(t, root, "shared/base.go", "package shared\n")
			writeWindowsFixture(t, root, "shared/shared_test.go", windowsTestFile("shared", "TestShared"))
			if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.missing {
				list = filepath.Join(root, "missing-list.txt")
			} else {
				writeWindowsFixture(t, root, "test-windows-only.txt", tc.content)
			}
			code, output, stderr := invokeWindowsOnly("select", "--root", root, "--list", list)
			if tc.emptyOK {
				if code != 0 || output != "" || stderr != "" {
					t.Fatalf("empty list: exit=%d output=%q stderr=%q", code, output, stderr)
				}
				return
			}
			if code == 0 || !strings.Contains(strings.ToLower(stderr), strings.ToLower(tc.reason)) {
				t.Fatalf("bad list: exit=%d output=%q stderr=%q; want nonzero and reason containing %q", code, output, stderr, tc.reason)
			}
		})
	}
}

func TestWindowsOnlyVerifierNeedsAPassLinePerSelectedName(t *testing.T) {
	const passA = "--- PASS: TestA (0.00s)\n"
	const passAB = "--- PASS: TestAB (0.00s)\n"
	for _, tc := range []struct {
		name, log string
		wantOK    bool
	}{
		{"all_pass", "=== RUN   TestA\n" + passA + passAB + "ok fixture.invalid/selection/sample 0.01s\n", true},
		{"missing_name", passA, false},
		{"skip", passA + passAB + "--- SKIP: TestA (0.00s)\n", false},
		{"fail", passA + passAB + "--- FAIL: TestAB (0.00s)\n", false},
		{"ok_only", "ok fixture.invalid/selection/sample 0.01s\n", false},
		{"no_tests", "testing: warning: no tests to run\nPASS\nok fixture.invalid/selection/sample 0.01s [no tests to run]\n", false},
		{"subtest_only", "    --- PASS: TestA/child (0.00s)\n" + passAB, false},
		{"unindented_subtest", "--- PASS: TestA/child (0.00s)\n" + passAB, false},
		{"duplicate_pass", passA + passAB + passA, true},
		{"child_skip_with_parent_pass", passA + passAB + "    --- SKIP: TestA/optional (0.00s)\n", true},
		{"unselected_skip", passA + passAB + "--- SKIP: TestOther (0.00s)\n", true},
		{"crlf", strings.ReplaceAll(passA+passAB, "\n", "\r\n"), true},
		{"prefix_collision", passAB, false},
		{"prefixed_text", "console: " + passA + passAB, false},
		{"indented_parent", "    " + passA + passAB, false},
		{"no_duration", "--- PASS: TestA\n" + passAB, false},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, list := windowsFixture(t)
			writeWindowsFixture(t, root, "sample/native_windows_test.go", windowsTestFile("sample", "TestA TestAB"))
			log := writeWindowsFixture(t, root, "native.log", tc.log)
			code, _, stderr := invokeWindowsOnly("verify", "--root", root, "--list", list, "--package", "./sample", "--log", log)
			if (code == 0) != tc.wantOK {
				t.Fatalf("verify exit=%d stderr=%q; want success=%v for log %q", code, stderr, tc.wantOK, tc.log)
			}
			if !tc.wantOK && !strings.Contains(stderr, "TestA") {
				t.Errorf("verification failure must name the missing/skipped/failed test: %q", stderr)
			}
		})
	}
}

// A raw log holds every listed package's output one after another, and a test
// name can repeat across packages. verify reads only its own package's section,
// the lines after the last summary line (ok, FAIL or ?) of any other package: a
// neighbor's PASS must not stand in for a missing one, and a neighbor's FAIL
// or SKIP must not fail a package that passed (ga-4cdgrbt6, contract item 4).
func TestWindowsOnlyVerifierReadsOnlyThePackagesOwnSection(t *testing.T) {
	const (
		passes  = "--- PASS: TestA (0.00s)\n--- PASS: TestAB (0.00s)\n"
		noTests = "testing: warning: no tests to run\nPASS\n"
		own     = "ok  \tfixture.invalid/selection/sample\t0.01s\n"
	)
	for _, tc := range []struct {
		name, log string
		wantOK    bool
	}{
		{"neighbor_pass_does_not_stand_in", passes + "ok  \tfixture.invalid/selection/other\t0.05s\n" + noTests + own, false},
		{"failed_neighbor_summary_is_a_boundary", passes + "FAIL\tfixture.invalid/selection/other\t0.05s\n" + noTests + own, false},
		{"untested_neighbor_summary_is_a_boundary", passes + "?   \tfixture.invalid/selection/other\t[no test files]\n" + noTests + own, false},
		{"longer_package_name_is_a_neighbor", passes + "ok  \tfixture.invalid/selection/sample2\t0.05s\n" + noTests + own, false},
		{"half_the_names_from_the_neighbor", "--- PASS: TestA (0.00s)\nok  \tfixture.invalid/selection/other\t0.05s\n--- PASS: TestAB (0.00s)\n" + own, false},
		{"neighbor_fail_and_skip_are_not_ours", "--- FAIL: TestA (0.00s)\n--- SKIP: TestAB (0.00s)\nFAIL\tfixture.invalid/selection/other\t0.05s\n" + passes + own, true},
		{"crlf_boundary", strings.ReplaceAll("--- FAIL: TestA (0.00s)\nFAIL\tfixture.invalid/selection/other\t0.05s\n"+passes+own, "\n", "\r\n"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, list := windowsFixture(t)
			writeWindowsFixture(t, root, "sample/native_windows_test.go", windowsTestFile("sample", "TestA TestAB"))
			log := writeWindowsFixture(t, root, "native.log", tc.log)
			code, _, stderr := invokeWindowsOnly("verify", "--root", root, "--list", list, "--package", "./sample", "--log", log)
			if (code == 0) != tc.wantOK {
				t.Fatalf("verify exit=%d stderr=%q; want success=%v for log %q", code, stderr, tc.wantOK, tc.log)
			}
			if !tc.wantOK && !strings.Contains(stderr, "TestA") {
				t.Errorf("verification failure must name the missing test: %q", stderr)
			}
		})
	}
}

// go test applies the toolchain's tags, including the default GOAMD64=v1
// feature tag, and registers a *T test from a dot-imported testing package.
// Each form sits beside an ordinary Windows test, so a selection that drops it
// still selects something and only the exact name set catches the gap.
func TestWindowsOnlySelectionKeepsToolTagsAndDotImports(t *testing.T) {
	root, list := windowsFixture(t)
	writeWindowsFixture(t, root, "sample/ordinary_windows_test.go", windowsTestFile("sample", "TestOrdinary"))
	writeWindowsFixture(t, root, "sample/feature_test.go", "//go:build windows && amd64.v1\n\n"+windowsTestFile("sample", "TestAMD64V1"))
	writeWindowsFixture(t, root, "sample/v2_test.go", "//go:build windows && amd64.v2\n\n"+windowsTestFile("sample", "TestAMD64V2"))
	writeWindowsFixture(t, root, "sample/arm_test.go", "//go:build windows && arm64.v8.0\n\n"+windowsTestFile("sample", "TestARMFeature"))
	writeWindowsFixture(t, root, "sample/dot_windows_test.go", "package sample\nimport . \"testing\"\nfunc TestDot(t *T) {}\nfunc TestDotWrong(t *M) {}\n")
	requireWindowsSelection(t, root, list, map[string][]string{
		"./sample": {"TestAMD64V1", "TestDot", "TestOrdinary"},
	})
}

// The host's own architecture feature tags never leak into the target
// contexts, whatever host runs the selector; goexperiment tags carry over.
func TestWindowsOnlyTargetToolTagsIgnoreTheHostArchitecture(t *testing.T) {
	for _, host := range [][]string{
		{"goexperiment.greenteagc", "arm64.v8.0", "arm64.v8.1"},
		{"goexperiment.greenteagc", "amd64.v1", "amd64.v2", "amd64.v3"},
	} {
		got := targetToolTags(host)
		if want := []string{"goexperiment.greenteagc", "amd64.v1"}; !slices.Equal(got, want) {
			t.Errorf("targetToolTags(%q) = %q, want %q", host, got, want)
		}
	}
}

// A package whose .go files are symlinks is still a package: a local Bazel test
// run exposes every runfile as a symlink, so the scan classifies an entry by
// what it points to and not by the link itself. A directory that is merely
// named like a Go file is still not a file.
func TestWindowsOnlySelectionFollowsSymlinkedGoFiles(t *testing.T) {
	root, list := windowsFixture(t)
	if err := os.Remove(filepath.Join(root, "sample", "base.go")); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"base.go":                "package sample\n",
		"native_windows_test.go": windowsTestFile("sample", "TestNative"),
		"shared_test.go":         windowsTestFile("sample", "TestShared"),
	} {
		target := writeWindowsFixture(t, root, "real/"+name, body)
		if err := os.Symlink(target, filepath.Join(root, "sample", name)); err != nil {
			t.Skipf("cannot create a symlink on this host: %v", err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "sample", "dir_windows_test.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	requireWindowsSelection(t, root, list, map[string][]string{
		"./sample": {"TestNative"},
	})
}
