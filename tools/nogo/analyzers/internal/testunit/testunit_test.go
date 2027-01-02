package testunit_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/tools/nogo/analyzers/internal/testunit"
)

const module = "github.com/gastownhall/gascity"

// repoRoot is the repository root: the runfiles workspace under Bazel, five
// directories up from this package otherwise.
func repoRoot() string {
	if root, ws := os.Getenv("TEST_SRCDIR"), os.Getenv("TEST_WORKSPACE"); root != "" && ws != "" {
		return filepath.Join(root, ws)
	}
	return filepath.Join("..", "..", "..", "..", "..")
}

// packages walks the Go files under root and returns, per import path,
// whether the package has an internal test file: a _test.go file whose package
// clause does not end in _test. Build constraints do not exclude a file.
// Directories holding only test files are not packages a library unit exists
// for, and are left out.
func packages(t *testing.T, root string) map[string]bool {
	t.Helper()
	library := map[string]bool{}
	internal := map[string]bool{}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			skip := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, "bazel-") ||
				name == "testdata" || name == "node_modules" || name == "third_party" || name == "worktrees"
			if skip && file != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		for _, group := range f.Comments {
			for _, c := range group.List {
				if c.Text == "//go:build ignore" {
					return nil
				}
			}
		}
		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}
		pkg := path.Join(module, filepath.ToSlash(rel))
		switch {
		case !strings.HasSuffix(name, "_test.go"):
			library[pkg] = true
		case !strings.HasSuffix(f.Name.Name, "_test"):
			internal[pkg] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	out := make(map[string]bool, len(library))
	for pkg := range library {
		out[pkg] = internal[pkg]
	}
	return out
}

// listErrors names every package on which listed and the repository disagree.
func listErrors(listed, hasInternalTest map[string]bool) []string {
	var out []string
	for pkg, tested := range hasInternalTest {
		if !tested && !listed[pkg] {
			out = append(out, pkg+" has no internal test file: add it to Untested in untested.go")
		}
	}
	for pkg := range listed {
		switch tested, ok := hasInternalTest[pkg]; {
		case !ok:
			out = append(out, pkg+" is in Untested but has no Go library: remove it from untested.go")
		case tested:
			out = append(out, pkg+" is in Untested but has an internal test file: remove it from untested.go")
		}
	}
	sort.Strings(out)
	return out
}

func TestUntestedMatchesTheRepository(t *testing.T) {
	found := packages(t, repoRoot())
	// Guards against a walk that saw only part of the tree.
	for _, pkg := range []string{module, module + "/cmd/gc", module + "/internal/config"} {
		if _, ok := found[pkg]; !ok {
			t.Fatalf("the walk of %s did not find %s", repoRoot(), pkg)
		}
	}
	for _, msg := range listErrors(testunit.Untested, found) {
		t.Error(msg)
	}
}

func TestPackagesAndListErrors(t *testing.T) {
	root := t.TempDir()
	for name, src := range map[string]string{
		"none/a.go":             "package none\n",
		"internal/a.go":         "package internal\n",
		"internal/a_test.go":    "package internal\n",
		"export/a.go":           "package export\n",
		"export/export_test.go": "package export\n",
		"external/a.go":         "package external\n",
		"external/a_test.go":    "package external_test\n",
		"onlytests/a_test.go":   "package onlytests\n",
		"ignored/gen.go":        "//go:build ignore\n\npackage main\n",
		"none/testdata/x/x.go":  "package x\n",
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := packages(t, root)

	listed := map[string]bool{module + "/internal": true, module + "/gone": true, module + "/external": true}
	want := []string{
		module + "/gone is in Untested but has no Go library: remove it from untested.go",
		module + "/internal is in Untested but has an internal test file: remove it from untested.go",
		module + "/none has no internal test file: add it to Untested in untested.go",
	}
	if got := listErrors(listed, found); !slices.Equal(got, want) {
		t.Errorf("listErrors = %q\nwant %q", got, want)
	}
}
