package scripts_test

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// windowsGapPackage names a package directory (relative to the repository
// root) whose Windows build the whole-module gap inventory (ga-1buurzne) found
// broken. A non-empty files list restricts the check to those files of the
// package: the rest of the package carries production seams that are tracked
// separately (ga-c6388sbg's prerequisites S1 and S2) and are not this fix's.
type windowsGapPackage struct {
	dir   string
	files []string
}

var windowsGapPackages = []windowsGapPackage{
	{dir: "cmd/gc", files: []string{
		"class_flip_guard_verbs_test.go",
		"gc_beads_bd_detached_launch_test.go",
		"gc_beads_bd_health_data_read_test.go",
		"infra_scope_test.go",
		"main_test.go",
		"reconcile_exec_journeys_test.go",
	}},
	{dir: "cmd/gc-osc7501"},
	{dir: "examples/bd/dolt"},
	{dir: "internal/bootstrap/packs/core"},
	{dir: "internal/runtime/acp"},
	{dir: "internal/runtime/runtimetest", files: []string{"process_table_test.go"}},
	{dir: "internal/runtime/runtimetest/osc7501emitter"},
	{dir: "internal/runtime/tmux"},
	{dir: "internal/session"},
	{dir: "internal/sling"},
	{dir: "scripts"},
	{dir: "test/conversationlane/fakeruntime"},
}

// windowsUnixOnlySyscallNames are the syscall package members the Windows
// syscall package does not define. A file that builds for Windows must not
// name them. Both halves of the check cover the cmd/gc files listed in
// windowsGapPackages; cmd/gc's other production seams are outside this
// inventory and are tracked separately (ga-c6388sbg's prerequisites S1 and
// S2).
var windowsUnixOnlySyscallNames = map[string]bool{
	"Flock":   true,
	"Getpgid": true,
	"Getpgrp": true,
	"Kill":    true,
	"Mkfifo":  true,
	"Mknod":   true,
	"Setpgid": true,
	"Setsid":  true,
	"Statfs":  true,
}

// TestWindowsBuildHasNoUnixOnlyGaps reports the two Windows-only compile
// failures that a Linux build cannot see in the named packages: a file that
// builds for Windows using a package-level helper that only Unix-constrained
// files declare, and a file that builds for Windows naming a Unix-only syscall
// member. Fix the first by giving the user the same constraint as its helper (the
// file tests Unix-only behavior) or a portable helper twin (it tests portable
// behavior); fix the second by constraining the file.
func TestWindowsBuildHasNoUnixOnlyGaps(t *testing.T) {
	root := repoRoot(t)
	for _, pkg := range windowsGapPackages {
		pkg := pkg
		t.Run(pkg.dir, func(t *testing.T) {
			t.Parallel()
			for _, problem := range windowsGapProblems(t, filepath.Join(root, filepath.FromSlash(pkg.dir)), pkg.files) {
				t.Error(problem)
			}
		})
	}
}

// windowsGapFile is one parsed Go file of a package directory.
type windowsGapFile struct {
	name     string
	pkg      string
	file     *ast.File
	fset     *token.FileSet
	windows  bool
	unixOnly bool
}

func windowsGapProblems(t *testing.T, dir string, only []string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	windowsCtx := build.Default
	windowsCtx.GOOS, windowsCtx.GOARCH, windowsCtx.CgoEnabled = "windows", "amd64", false
	linuxCtx := build.Default
	linuxCtx.GOOS, linuxCtx.GOARCH, linuxCtx.CgoEnabled = "linux", "amd64", false

	var files []windowsGapFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		onWindows, err := windowsCtx.MatchFile(dir, name)
		if err != nil {
			t.Fatalf("match %s for windows: %v", name, err)
		}
		onLinux, err := linuxCtx.MatchFile(dir, name)
		if err != nil {
			t.Fatalf("match %s for linux: %v", name, err)
		}
		if !onWindows && !onLinux {
			continue
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, windowsGapFile{
			name: name, pkg: parsed.Name.Name, file: parsed, fset: fset,
			windows: onWindows, unixOnly: onLinux && !onWindows,
		})
	}

	// Top-level names, per package clause, declared by Windows files and by
	// Unix-only files.
	onWindowsNames := map[string]map[string]bool{}
	unixOnlyNames := map[string]map[string]bool{}
	for _, f := range files {
		into := onWindowsNames
		if f.unixOnly {
			into = unixOnlyNames
		}
		if into[f.pkg] == nil {
			into[f.pkg] = map[string]bool{}
		}
		for name := range f.file.Scope.Objects {
			into[f.pkg][name] = true
		}
	}

	var problems []string
	for _, f := range files {
		if !f.windows || len(only) > 0 && !slices.Contains(only, f.name) {
			continue
		}
		var missing []string
		seen := map[string]bool{}
		for _, id := range f.file.Unresolved {
			if seen[id.Name] {
				continue
			}
			seen[id.Name] = true
			if unixOnlyNames[f.pkg][id.Name] && !onWindowsNames[f.pkg][id.Name] {
				missing = append(missing, id.Name)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			problems = append(problems, f.name+" builds for windows but uses "+strings.Join(missing, ", ")+
				", declared only in files that do not build for windows")
		}
		syscallNames := windowsSyscallUses(f.file)
		if len(syscallNames) > 0 {
			problems = append(problems, f.name+" builds for windows but names unix-only syscall."+
				strings.Join(syscallNames, ", syscall."))
		}
	}
	sort.Strings(problems)
	return problems
}

// windowsSyscallUses returns the unix-only syscall members file names through
// the standard "syscall" import, sorted and de-duplicated.
func windowsSyscallUses(file *ast.File) []string {
	local := ""
	for _, imp := range file.Imports {
		if imp.Path.Value != `"syscall"` {
			continue
		}
		local = "syscall"
		if imp.Name != nil {
			local = imp.Name.Name
		}
	}
	if local == "" || local == "_" || local == "." {
		return nil
	}
	found := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok && x.Name == local && windowsUnixOnlySyscallNames[sel.Sel.Name] {
			found[sel.Sel.Name] = true
		}
		return true
	})
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
