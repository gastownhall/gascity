package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

func windowsListProblems(full, partial, selected string) []string {
	var problems []string
	fullSet := map[string]bool{}
	for _, pkg := range strings.Fields(full) {
		fullSet[pkg] = true
	}
	selections := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(selected, "\n"), "\n") {
		if line == "" {
			continue
		}
		pkg, expression, ok := strings.Cut(line, "\t")
		if !ok || selections[pkg] != "" {
			problems = append(problems, "malformed or duplicate selection: "+line)
		}
		selections[pkg] = expression
	}
	listed := map[string]bool{}
	for _, pkg := range strings.Fields(partial) {
		listed[pkg] = true
		if fullSet[pkg] {
			problems = append(problems, "lists overlap at "+pkg)
		}
		expression := selections[pkg]
		re, err := regexp.Compile(expression)
		if err != nil || expression == "" || re.MatchString("") || !strings.HasPrefix(expression, "^(Test") || !strings.HasSuffix(expression, ")$") {
			problems = append(problems, "no non-empty Windows-only selection for "+pkg)
		}
	}
	for pkg := range selections {
		if !listed[pkg] {
			problems = append(problems, "selection for unlisted package: "+pkg)
		}
	}
	return problems
}

func TestWindowsListsAreDisjointAndLive(t *testing.T) {
	root := bazeltest.RepoRoot(t)
	fullPath := filepath.Join(root, ".github", "windows-lane", "test.txt")
	partialPath := filepath.Join(root, ".github", "windows-lane", "test-windows-only.txt")
	full, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := os.ReadFile(partialPath)
	if err != nil {
		t.Fatalf("read transitional Windows-only list: %v", err)
	}
	code, selection, stderr := invokeWindowsOnly("select", "--root", root, "--list", partialPath)
	if code != 0 {
		t.Fatalf("derive live list from source: exit=%d stderr=%q", code, stderr)
	}
	for _, problem := range windowsListProblems(string(full), string(partial), selection) {
		t.Error(problem)
	}
}

func TestWindowsOnlyPolicyRejectsListMutations(t *testing.T) {
	for _, tc := range []struct {
		name, full, partial, selected, reason string
	}{
		{"overlap", "./sample\n", "./sample\n", "./sample\t^(TestNative)$\n", "overlap"},
		{"missing_selection", "./shared\n", "./sample\n", "", "non-empty"},
		{"empty_regex", "./shared\n", "./sample\n", "./sample\t^()$\n", "non-empty"},
		{"unknown_selection", "", "", "./sample\t^(TestNative)$\n", "unlisted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := windowsListProblems(tc.full, tc.partial, tc.selected)
			if !strings.Contains(strings.Join(problems, "; "), tc.reason) {
				t.Fatalf("mutation survived: %s; problems=%v", tc.reason, problems)
			}
		})
	}
	for _, tc := range []struct{ full, partial, selected string }{
		{"./shared\n", "./sample\n", "./sample\t^(TestNative)$\n"},
		{"./shared\n", "", ""},
	} {
		if problems := windowsListProblems(tc.full, tc.partial, tc.selected); len(problems) != 0 {
			t.Errorf("valid lists rejected: %v", problems)
		}
	}
}

func TestWindowsOnlySelectionAssertionsRejectMutations(t *testing.T) {
	want := map[string][]string{"./sample": {"TestSuffix", "TestConstraint"}}
	for _, tc := range []struct{ name, output string }{
		{"select_not_windows", "./sample\t^(TestConstraint|TestNotWindows|TestSuffix)$\n"},
		{"drop_suffix_rule", "./sample\t^(TestConstraint)$\n"},
		{"select_TestMain", "./sample\t^(TestConstraint|TestMain|TestSuffix)$\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if problems := selectionProblems(tc.output, want); len(problems) == 0 {
				t.Fatalf("selection mutation survived: %s", tc.name)
			}
		})
	}
	if problems := selectionProblems("./sample\t^(TestConstraint|TestSuffix)$\n", want); len(problems) != 0 {
		t.Fatal(fmt.Sprint(problems))
	}
}
