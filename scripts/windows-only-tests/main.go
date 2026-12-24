// Command windows-only-tests selects and verifies the transitional Windows-only
// native test list (.github/windows-lane/test-windows-only.txt).
//
// A package on that list cannot join the whole-package native allowlist yet, but
// some of its tests exist only on Windows. This command names those tests from
// source and checks, after `go test -v` ran them on a native Windows runner,
// that every one of them printed its own `--- PASS:` line. Its two subcommands:
//
//	select --list FILE [--root DIR]
//	    Print one `package<TAB>^(TestA|TestB)$` line per listed package, in list
//	    order. An empty list prints nothing.
//	verify --list FILE --package PKG --log FILE [--root DIR]
//	    Succeed only if the log holds a top-level `--- PASS:` line for every
//	    test select names for PKG, and no `--- FAIL:` or `--- SKIP:` line for any.
//
// A test is Windows-only when its file builds for windows/amd64 and does not
// build for linux/amd64 under the default build tags, whether by file name
// suffix or by a //go:build (or legacy // +build) line. Files that need an
// extra tag such as integration or cgo are never selected: the native lane runs
// with the default tags.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one subcommand and returns the process exit status: 0 on
// success, 1 when the list is bad or a test is unaccounted for, 2 for usage.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return fail(stderr, 2, "usage: windows-only-tests select|verify [flags]")
	}
	switch args[0] {
	case "select":
		return runSelect(args[1:], stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	default:
		return fail(stderr, 2, "unknown subcommand %q; want select or verify", args[0])
	}
}

// fail prints one message to stderr and returns code. It returns 2 itself if
// the message cannot be written, so an unwritable stderr is never a success.
func fail(stderr io.Writer, code int, format string, args ...any) int {
	if _, err := fmt.Fprintf(stderr, "windows-only-tests: "+format+"\n", args...); err != nil {
		return 2
	}
	return code
}

type options struct {
	root, list, pkg, log string
}

func parseOptions(name string, args []string, stderr io.Writer, withPackage bool) (options, bool) {
	var opts options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.root, "root", ".", "repository root the list's packages are relative to")
	fs.StringVar(&opts.list, "list", "", "Windows-only list file")
	if withPackage {
		fs.StringVar(&opts.pkg, "package", "", "listed package to verify, as written in the list")
		fs.StringVar(&opts.log, "log", "", "raw `go test -v` log")
	}
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || opts.list == "" ||
		(withPackage && (opts.pkg == "" || opts.log == "")) {
		return opts, false
	}
	return opts, true
}

func runSelect(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions("select", args, stderr, false)
	if !ok {
		return fail(stderr, 2, "usage: select --list FILE [--root DIR]")
	}
	selections, err := selectList(opts.root, opts.list)
	if err != nil {
		return fail(stderr, 1, "%v", err)
	}
	for _, s := range selections {
		if _, err := fmt.Fprintf(stdout, "%s\t%s\n", s.pkg, s.expression()); err != nil {
			return fail(stderr, 2, "write selection: %v", err)
		}
	}
	return 0
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions("verify", args, stderr, true)
	if !ok {
		return fail(stderr, 2, "usage: verify --list FILE --package PKG --log FILE [--root DIR]")
	}
	n, err := verifyLog(opts)
	if err != nil {
		return fail(stderr, 1, "%v", err)
	}
	if _, err := fmt.Fprintf(stdout, "verified %d Windows-only tests in %s\n", n, opts.pkg); err != nil {
		return fail(stderr, 2, "write result: %v", err)
	}
	return 0
}

// selection is one listed package and the Windows-only tests found in it.
type selection struct {
	pkg   string
	names []string
}

// expression is the anchored, sorted -run pattern naming exactly s.names.
func (s selection) expression() string {
	quoted := make([]string, len(s.names))
	for i, name := range s.names {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

var listLine = regexp.MustCompile(`^\./[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*$`)

// readList returns the package lines of a list file, each validated. The list
// grammar is test.txt's: one `./dir` per line, no comments, blanks or wildcards.
func readList(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read list: %w", err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	var pkgs []string
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if err := checkListLine(line); err != nil {
			return nil, fmt.Errorf("list %s line %d: %w", file, i+1, err)
		}
		if slices.Contains(pkgs, line) {
			return nil, fmt.Errorf("list %s line %d: duplicate package %s", file, i+1, line)
		}
		pkgs = append(pkgs, line)
	}
	return pkgs, nil
}

func checkListLine(line string) error {
	if !listLine.MatchString(line) {
		return fmt.Errorf("%q is not a plain ./directory (no blank, comment, wildcard, whitespace or absolute path)", line)
	}
	rel := strings.TrimPrefix(line, "./")
	if path.Clean(rel) != rel || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return fmt.Errorf("%q is not a clean path inside the repository", line)
	}
	for _, segment := range strings.Split(rel, "/") {
		if strings.Trim(segment, ".") == "" {
			return fmt.Errorf("%q has a dot-only path element", line)
		}
	}
	return nil
}

func selectList(root, list string) ([]selection, error) {
	pkgs, err := readList(list)
	if err != nil {
		return nil, err
	}
	var selections []selection
	for _, pkg := range pkgs {
		names, err := windowsOnlyTests(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(pkg, "./"))))
		if err != nil {
			return nil, fmt.Errorf("package %s: %w", pkg, err)
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("package %s has no Windows-only tests; remove it from %s", pkg, list)
		}
		selections = append(selections, selection{pkg: pkg, names: names})
	}
	return selections, nil
}

var (
	windowsContext = buildContext("windows")
	linuxContext   = buildContext("linux")
)

func buildContext(goos string) build.Context {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.Compiler, ctx.CgoEnabled = goos, "amd64", "gc", false
	ctx.BuildTags, ctx.ToolTags = nil, targetToolTags(build.Default.ToolTags)
	return ctx
}

// targetToolTags returns the toolchain tags `go test` applies to a default
// windows/amd64 or linux/amd64 build: the toolchain's goexperiment tags, kept
// as they are, plus the default GOAMD64=v1 feature tag in place of the host's
// own architecture feature tags.
func targetToolTags(hostTags []string) []string {
	var tags []string
	for _, tag := range hostTags {
		if strings.HasPrefix(tag, "goexperiment.") {
			tags = append(tags, tag)
		}
	}
	return append(tags, "amd64.v1")
}

// windowsOnlyTests returns the sorted names of the tests `go test` registers
// from the package's test files that build on Windows but not on Linux.
func windowsOnlyTests(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read package directory: %w", err)
	}
	var hasGo bool
	var names []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		// Stat follows symlinks, which DirEntry.Type does not: a local Bazel
		// test run exposes every runfile as one.
		info, err := os.Stat(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		hasGo = true
		if !strings.HasSuffix(entry.Name(), "_test.go") || !windowsOnlyFile(dir, entry.Name()) {
			continue
		}
		found, err := registeredTests(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		names = append(names, found...)
	}
	if !hasGo {
		return nil, fmt.Errorf("not a Go package: %s has no .go files", dir)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// windowsOnlyFile reports whether the file builds for windows/amd64 and not for
// linux/amd64 under default tags. A file go/build cannot read is not selected
// here; registeredTests reports the parse error if it is.
func windowsOnlyFile(dir, name string) bool {
	onWindows, err := windowsContext.MatchFile(dir, name)
	if err != nil || !onWindows {
		return false
	}
	onLinux, err := linuxContext.MatchFile(dir, name)
	return err == nil && !onLinux
}

// registeredTests returns the names `go test` runs from one file: top-level
// functions named Test plus a non-lowercase rune, taking only *testing.T. The
// testing import may be aliased or dot-imported (alias "."), in which case the
// parameter is a bare *T; TestMain is the test binary's entry point.
func registeredTests(file string) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", file, err)
	}
	alias := testingAlias(parsed)
	if alias == "" {
		return nil, nil
	}
	var names []string
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && isTestFunc(fn, alias) {
			names = append(names, fn.Name.Name)
		}
	}
	return names, nil
}

func testingAlias(file *ast.File) string {
	for _, spec := range file.Imports {
		if spec.Path.Value != `"testing"` {
			continue
		}
		switch {
		case spec.Name == nil:
			return "testing"
		case spec.Name.Name == "_":
			return ""
		default:
			return spec.Name.Name
		}
	}
	return ""
}

func isTestFunc(fn *ast.FuncDecl, alias string) bool {
	name := fn.Name.Name
	if fn.Recv != nil || name == "TestMain" || !strings.HasPrefix(name, "Test") {
		return false
	}
	if rest := name[len("Test"):]; rest != "" {
		if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLower(r) {
			return false
		}
	}
	typ := fn.Type
	if (typ.TypeParams != nil && len(typ.TypeParams.List) > 0) || (typ.Results != nil && len(typ.Results.List) > 0) {
		return false
	}
	if len(typ.Params.List) != 1 || len(typ.Params.List[0].Names) > 1 {
		return false
	}
	return isTestingTPointer(typ.Params.List[0].Type, alias)
}

// isTestingTPointer reports whether expr is *alias.T, or a bare *T when the
// testing package is dot-imported (alias ".").
func isTestingTPointer(expr ast.Expr, alias string) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	if alias == "." {
		ident, ok := star.X.(*ast.Ident)
		return ok && ident.Name == "T"
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == alias
}

var (
	resultLine  = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+) \(\d+(?:\.\d+)?s\)$`)
	summaryLine = regexp.MustCompile(`^(?:ok|FAIL|\?)\s+(\S+)(?:\s|$)`)
	moduleLine  = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)"?\s*$`)
)

// verifyLog checks the package's section of the log against its selection and
// returns how many tests it accounted for.
func verifyLog(opts options) (int, error) {
	selections, err := selectList(opts.root, opts.list)
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(selections, func(s selection) bool { return s.pkg == opts.pkg })
	if i < 0 {
		return 0, fmt.Errorf("package %s is not in list %s", opts.pkg, opts.list)
	}
	module, err := modulePath(opts.root)
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(opts.log)
	if err != nil {
		return 0, fmt.Errorf("read log: %w", err)
	}
	section := packageSection(string(data), module+"/"+strings.TrimPrefix(opts.pkg, "./"))
	results := map[string]map[string]bool{}
	for _, line := range section {
		if m := resultLine.FindStringSubmatch(line); m != nil {
			if results[m[2]] == nil {
				results[m[2]] = map[string]bool{}
			}
			results[m[2]][m[1]] = true
		}
	}
	var problems []string
	for _, name := range selections[i].names {
		switch got := results[name]; {
		case got["FAIL"]:
			problems = append(problems, name+" reported --- FAIL")
		case got["SKIP"]:
			problems = append(problems, name+" reported --- SKIP")
		case !got["PASS"]:
			problems = append(problems, name+" has no top-level --- PASS line")
		}
	}
	if len(problems) > 0 {
		return 0, fmt.Errorf("the Windows-only tests of %s are not all accounted for in %s: %s", opts.pkg, opts.log, strings.Join(problems, "; "))
	}
	return len(selections[i].names), nil
}

func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	m := moduleLine.FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("go.mod under %s has no module line", root)
	}
	return string(m[1]), nil
}

// packageSection returns the lines of the log that belong to importPath. The
// log holds many packages' output, and a test name can repeat across packages,
// so the section starts after the last summary line (ok, FAIL or ?) of any
// other package.
func packageSection(log, importPath string) []string {
	lines := strings.Split(log, "\n")
	start := 0
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
		if m := summaryLine.FindStringSubmatch(lines[i]); m != nil && m[1] != importPath {
			start = i + 1
		}
	}
	return lines[start:]
}
