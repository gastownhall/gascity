package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The 1.5.x line never migrates a beads store (gc v1.5.2 owner decision D5).
//
// beads 1.4.0's schema upgrade is one-way: after `bd migrate schema` a bd
// 1.3.x, and the beads v1.3.2 library this gc links, refuse the store. So the
// upgrade is the operator's, run by hand after a backup, and gc only detects
// that it is pending and prints the steps. gascity#7265 (4c7b434b7) and
// #9273 (754b6990d) taught main's bd pack and gc to run `bd migrate schema`
// themselves, and #7214 (64edbb1bea) has gc set BD_ALLOW_REMOTE_MIGRATE so
// the linked library migrates on open; none is on this line, and this guard
// fails if any of them, or anything like them, is ever backported.
//
// It scans what a release ships: every non-test Go file and every other file
// under cmd/, internal/, pkg/, examples/ and contrib/ (the bundled packs and
// their scripts live under examples/ and internal/bootstrap/packs/, the core
// pack's provider overlays under dot-directories such as .codex/). It skips
// _test.go files, testdata/, node_modules/, .git/, .gc/ and .beads/
// directories, and the repo's test/ and scripts/ trees, which are test and CI
// harnesses: the acceptance split-storage row and the bd bridge gate run
// `bd migrate schema` as the operator would.
//
// What it flags:
//   - Go: "migrate" followed by "schema", or by nothing but flags up to a
//     "--force" (bd's forced migrate), among a call's arguments or a
//     composite literal's elements (bd's argv form, whatever runs it); a
//     shell -c script that runs either or sets a consent variable, whether
//     the script is a string or a call that builds one, such as fmt.Sprintf;
//     setting BD_ALLOW_MIGRATE or BD_ALLOW_REMOTE_MIGRATE, which let bd
//     migrate on open, through an os.Setenv-style call, an environ entry or
//     a map key; and any string literal or constant equal to one of those
//     names that is not the argument of os.Getenv or os.LookupEnv.
//     A string resolves when it is a literal, a constant, or a + concatenation
//     of those. A constant resolves wherever this module declares it: in the
//     same file, in another file of the package, or in another package that
//     the file imports (pkg.Name). Variables, function results, dot imports
//     and packages outside this module do not resolve. Operator guidance text
//     that names the command ("run `bd migrate schema`") is not flagged: it is
//     one string, not an argv.
//   - Every other file: a `migrate schema` or forced `migrate --force`
//     command, or a BD_ALLOW_*MIGRATE= assignment, on a line that is not a #
//     comment or plain guidance (an echo/printf/log/warn/info/die/fail line
//     with no unquoted ;, | or &&, and no $( or backtick command
//     substitution).
//
// A deliberate, reviewed exception goes in noAutoMigrateAllowed with its
// reason. On this line there is none.
var noAutoMigrateAllowed = map[string]string{}

// noAutoMigrateShippedRoots are the trees a release builds or embeds.
var noAutoMigrateShippedRoots = []string{"cmd", "internal", "pkg", "examples", "contrib"}

// noAutoMigrateSentinels must be scanned on every run: the bd pack's script,
// the one gc verb that does hand a scope to `bd migrate` (from-server-to-
// proxied-server, an explicit operator command), and the store factory. A
// missing one means the walk broke, not that the tree is clean.
var noAutoMigrateSentinels = []string{
	"examples/bd/assets/scripts/gc-beads-bd.sh",
	"cmd/gc/cmd_beads_city_migrate_proxied.go",
	"internal/beads/factory.go",
}

// noAutoMigrateEnvNames are bd's migration consent variables.
var noAutoMigrateEnvNames = []string{"BD_ALLOW_MIGRATE", "BD_ALLOW_REMOTE_MIGRATE"}

// noAutoMigrateSkipDir reports whether the walk skips a directory: test
// fixtures, installed node modules, and version-control and runtime state.
// Other dot-directories ship: the core pack embeds its provider overlays
// (.codex/, .github/ and the like) with all:overlay, and providers run them.
func noAutoMigrateSkipDir(name string) bool {
	switch name {
	case "testdata", "node_modules", ".git", ".gc", ".beads":
		return true
	}
	return false
}

func TestNoShippedCodeRunsBDMigrateSchema(t *testing.T) {
	root := repoRootForLint(t)
	module := noAutoMigrateModulePath(t, root)
	var findings []string
	scanned := map[string]bool{}
	goSrcs := map[string][]byte{}
	for _, top := range noAutoMigrateShippedRoots {
		dir := filepath.Join(root, top)
		if _, err := os.Stat(dir); err != nil {
			if top == "pkg" || top == "contrib" {
				continue
			}
			t.Fatalf("shipped root %s: %v", top, err)
		}
		err := filepath.WalkDir(dir, func(walked string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if walked != dir && noAutoMigrateSkipDir(name) {
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(root, walked)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(name, "_test.go") || name == "BUILD.bazel" {
				return nil
			}
			data, readErr := os.ReadFile(walked)
			if readErr != nil {
				return readErr
			}
			scanned[rel] = true
			if strings.HasSuffix(name, ".go") {
				goSrcs[rel] = data
				return nil
			}
			if _, ok := noAutoMigrateAllowed[rel]; !ok {
				findings = append(findings, noAutoMigrateTextFindings(rel, data)...)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
	tree := newNoAutoMigrateGoTree(t, module, goSrcs)
	for _, f := range tree.findings() {
		if _, ok := noAutoMigrateAllowed[f.rel]; !ok {
			findings = append(findings, f.String())
		}
	}
	for _, s := range noAutoMigrateSentinels {
		if !scanned[s] {
			t.Errorf("sentinel %s was not scanned; the walk is broken (scanned %d files)", s, len(scanned))
		}
	}
	if len(goSrcs) < 200 {
		t.Errorf("scanned only %d non-test Go files; the walk is broken", len(goSrcs))
	}
	if tree.resolvedImports == 0 {
		t.Errorf("no import of a %s package resolved to a scanned directory; constants from other packages no longer resolve", module)
	}
	for rel := range noAutoMigrateAllowed {
		if !scanned[rel] {
			t.Errorf("noAutoMigrateAllowed names %s, which no longer exists; drop the entry", rel)
		}
	}
	if len(findings) > 0 {
		sort.Strings(findings)
		t.Fatalf("gc v1.5.x must never migrate a beads store (owner decision D5): the operator runs `bd migrate schema` by hand, "+
			"after a backup, and gc only detects and explains a pending migration. Shipped code that runs it or consents to it:\n  %s",
			strings.Join(findings, "\n  "))
	}
}

// noAutoMigrateModulePath reads the module path from go.mod, so an import of
// another package of this module resolves to that package's directory.
func noAutoMigrateModulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`)
		}
	}
	t.Fatalf("go.mod has no module line")
	return ""
}

// noAutoMigrateGoTree is the shipped Go code, parsed once so that a constant
// resolves wherever this module declares it.
type noAutoMigrateGoTree struct {
	fset      *token.FileSet
	files     []*noAutoMigrateGoFile
	pkgConsts map[string]map[string]string // package dir -> constant -> value
	// resolvedImports counts the imports that name a scanned package of this
	// module, so a scan can tell that cross-package resolution still works.
	resolvedImports int
}

type noAutoMigrateGoFile struct {
	rel     string
	dir     string
	syntax  *ast.File
	imports map[string]string // name the file uses for a package -> its dir
	consts  map[string]string // constants this file declares, at any scope
}

type noAutoMigrateFinding struct {
	rel  string
	line int
	what string
}

func (f noAutoMigrateFinding) String() string {
	return f.rel + ":" + strconv.Itoa(f.line) + ": " + f.what
}

// newNoAutoMigrateGoTree parses the Go files of srcs, keyed by slash-separated
// path from the module root, and resolves their string constants.
func newNoAutoMigrateGoTree(t *testing.T, module string, srcs map[string][]byte) *noAutoMigrateGoTree {
	t.Helper()
	tr := &noAutoMigrateGoTree{fset: token.NewFileSet(), pkgConsts: map[string]map[string]string{}}
	rels := make([]string, 0, len(srcs))
	for rel := range srcs {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	pkgNames := map[string]string{}
	for _, rel := range rels {
		syntax, err := parser.ParseFile(tr.fset, rel, srcs[rel], parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		dir := path.Dir(rel)
		pkgNames[dir] = syntax.Name.Name
		tr.files = append(tr.files, &noAutoMigrateGoFile{
			rel: rel, dir: dir, syntax: syntax,
			imports: map[string]string{}, consts: map[string]string{},
		})
	}
	prefix := module + "/"
	for _, f := range tr.files {
		for _, imp := range f.syntax.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil || !strings.HasPrefix(importPath, prefix) {
				continue
			}
			dir := strings.TrimPrefix(importPath, prefix)
			name, ok := pkgNames[dir]
			if !ok {
				continue
			}
			if imp.Name != nil {
				name = imp.Name.Name
			}
			if name == "_" || name == "." {
				continue
			}
			f.imports[name] = dir
			tr.resolvedImports++
		}
	}
	// Repeat until a pass resolves nothing new, so a constant built from
	// another resolves whichever file or package declares either.
	for changed := true; changed; {
		changed = false
		for _, f := range tr.files {
			for _, decl := range f.syntax.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					changed = tr.collectConsts(f, d, true) || changed
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					ast.Inspect(d.Body, func(n ast.Node) bool {
						if g, ok := n.(*ast.GenDecl); ok {
							changed = tr.collectConsts(f, g, false) || changed
						}
						return true
					})
				}
			}
		}
	}
	return tr
}

// collectConsts records the not yet known string constants of one
// declaration that now resolve; package-level ones also join their package's
// table. It reports whether it recorded any.
func (tr *noAutoMigrateGoTree) collectConsts(f *noAutoMigrateGoFile, d *ast.GenDecl, pkgLevel bool) bool {
	if d.Tok != token.CONST {
		return false
	}
	added := false
	for _, spec := range d.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		for i, name := range vs.Names {
			if i >= len(vs.Values) {
				continue
			}
			if _, known := f.consts[name.Name]; known {
				continue
			}
			v, ok := tr.str(f, vs.Values[i])
			if !ok {
				continue
			}
			f.consts[name.Name] = v
			if pkgLevel {
				if tr.pkgConsts[f.dir] == nil {
					tr.pkgConsts[f.dir] = map[string]string{}
				}
				tr.pkgConsts[f.dir][name.Name] = v
			}
			added = true
		}
	}
	return added
}

// str evaluates a string literal, a constant, or a parenthesized or +
// concatenation of those, as seen from file f.
func (tr *noAutoMigrateGoTree) str(f *noAutoMigrateGoFile, e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(e.Value)
		return v, err == nil
	case *ast.Ident:
		if v, ok := f.consts[e.Name]; ok {
			return v, true
		}
		v, ok := tr.pkgConsts[f.dir][e.Name]
		return v, ok
	case *ast.SelectorExpr:
		pkg, ok := e.X.(*ast.Ident)
		if !ok {
			return "", false
		}
		dir, ok := f.imports[pkg.Name]
		if !ok {
			return "", false
		}
		v, ok := tr.pkgConsts[dir][e.Sel.Name]
		return v, ok
	case *ast.ParenExpr:
		return tr.str(f, e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, ok := tr.str(f, e.X)
		if !ok {
			return "", false
		}
		r, ok := tr.str(f, e.Y)
		return l + r, ok
	}
	return "", false
}

// findings reports every place the tree runs a bd migration or consents to one.
func (tr *noAutoMigrateGoTree) findings() []noAutoMigrateFinding {
	var out []noAutoMigrateFinding
	for _, f := range tr.files {
		out = append(out, tr.fileFindings(f)...)
	}
	return out
}

// fileFindings reports each place one file runs `bd migrate`, sets a bd
// migration consent variable, or names one other than to read it.
func (tr *noAutoMigrateGoTree) fileFindings(f *noAutoMigrateGoFile) []noAutoMigrateFinding {
	var out []noAutoMigrateFinding
	reported := map[token.Pos]bool{}
	report := func(pos token.Pos, what string) {
		if reported[pos] {
			return
		}
		reported[pos] = true
		out = append(out, noAutoMigrateFinding{rel: f.rel, line: tr.fset.Position(pos).Line, what: what})
	}
	// reads holds the arguments of os.Getenv and os.LookupEnv: naming a
	// consent variable to read it consents to nothing.
	reads := map[token.Pos]bool{}
	checkSeq := func(exprs []ast.Expr) {
		for i, e := range exprs {
			v, ok := tr.str(f, e)
			if ok && v == "migrate" {
				if what, runs := tr.migrateArgv(f, exprs[i+1:]); runs {
					report(e.Pos(), what)
				}
			}
			if i > 0 {
				if prev, isFlag := tr.str(f, exprs[i-1]); isFlag && prev == "-c" {
					for _, script := range tr.scriptStrings(f, e) {
						if what, runs := noAutoMigrateShellRuns(script); runs {
							report(e.Pos(), what+" in a shell -c script")
							break
						}
						if noAutoMigrateEnvShellRE.MatchString(script) {
							report(e.Pos(), "sets a bd migration consent variable in a shell -c script")
							break
						}
					}
				}
			}
			if ok {
				if name, isEnv := noAutoMigrateEnvAssignment(v); isEnv {
					report(e.Pos(), "sets "+name+" (lets bd migrate on open)")
				}
			}
		}
	}
	ast.Inspect(f.syntax, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if len(n.Args) > 0 && noAutoMigrateIsEnvRead(n.Fun) {
				reads[n.Args[0].Pos()] = true
			}
			checkSeq(n.Args)
			if len(n.Args) >= 1 && noAutoMigrateIsSetter(n.Fun) {
				if v, ok := tr.str(f, n.Args[0]); ok && noAutoMigrateIsEnvName(v) {
					report(n.Args[0].Pos(), "sets "+v+" (lets bd migrate on open)")
				}
			}
		case *ast.CompositeLit:
			var plain []ast.Expr
			for _, elt := range n.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					plain = append(plain, elt)
					continue
				}
				if k, ok := tr.str(f, kv.Key); ok && noAutoMigrateIsEnvName(k) {
					report(kv.Key.Pos(), "sets "+k+" (lets bd migrate on open)")
				}
			}
			checkSeq(plain)
		case *ast.AssignStmt:
			// env["BD_ALLOW_MIGRATE"] = "1", env[beads.SomeKey] = "1"
			for _, lhs := range n.Lhs {
				if idx, ok := lhs.(*ast.IndexExpr); ok {
					if k, ok := tr.str(f, idx.Index); ok && noAutoMigrateIsEnvName(k) {
						report(idx.Index.Pos(), "sets "+k+" (lets bd migrate on open)")
					}
				}
			}
		case *ast.ValueSpec:
			// const BDAllowRemoteMigrateEnvKey = "BD_ALLOW_REMOTE_MIGRATE"
			for _, val := range n.Values {
				if v, ok := tr.str(f, val); ok && noAutoMigrateIsEnvName(v) {
					report(val.Pos(), "declares "+v+", a bd migration consent variable, outside os.Getenv/os.LookupEnv")
				}
			}
		case *ast.BasicLit:
			if v, ok := tr.str(f, n); ok && noAutoMigrateIsEnvName(v) && !reads[n.Pos()] {
				report(n.Pos(), "names "+v+", a bd migration consent variable, outside os.Getenv/os.LookupEnv")
			}
		}
		return true
	})
	return out
}

// migrateArgv reports whether the arguments that follow a "migrate" make bd
// migrate: "schema" next, or nothing but flags up to a "--force" (bd's forced
// migrate). Another subcommand, such as from-server-to-proxied-server, does
// not.
func (tr *noAutoMigrateGoTree) migrateArgv(f *noAutoMigrateGoFile, rest []ast.Expr) (string, bool) {
	for i, e := range rest {
		v, ok := tr.str(f, e)
		if !ok {
			return "", false
		}
		if i == 0 && v == "schema" {
			return `runs bd "migrate", "schema"`, true
		}
		if !strings.HasPrefix(v, "-") {
			return "", false
		}
		if v == "--force" || v == "--force=true" {
			return `runs bd "migrate" with "--force"`, true
		}
	}
	return "", false
}

// scriptStrings returns the strings an argument contributes to a shell
// script: its own value, or the string arguments of a call that builds the
// script, such as fmt.Sprintf's format.
func (tr *noAutoMigrateGoTree) scriptStrings(f *noAutoMigrateGoFile, e ast.Expr) []string {
	if v, ok := tr.str(f, e); ok {
		return []string{v}
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil
	}
	var out []string
	for _, arg := range call.Args {
		if v, ok := tr.str(f, arg); ok {
			out = append(out, v)
		}
	}
	return out
}

// noAutoMigrateIsSetter is a call that sets an environment variable by name:
// os.Setenv, an env builder's Set/With, and the like.
func noAutoMigrateIsSetter(fun ast.Expr) bool {
	var name string
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		name = f.Sel.Name
	case *ast.Ident:
		name = f.Name
	}
	switch name {
	case "Setenv", "Set", "With", "setEnv", "setenv":
		return true
	}
	return false
}

// noAutoMigrateIsEnvRead is os.Getenv or os.LookupEnv.
func noAutoMigrateIsEnvRead(fun ast.Expr) bool {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "os" && (sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv")
}

func noAutoMigrateIsEnvName(v string) bool {
	for _, name := range noAutoMigrateEnvNames {
		if v == name {
			return true
		}
	}
	return false
}

// noAutoMigrateEnvAssignment matches an environ entry, "BD_ALLOW_MIGRATE=1".
func noAutoMigrateEnvAssignment(v string) (string, bool) {
	for _, name := range noAutoMigrateEnvNames {
		if strings.HasPrefix(strings.TrimSpace(v), name+"=") {
			return name, true
		}
	}
	return "", false
}

var (
	noAutoMigrateShellRE      = regexp.MustCompile(`(^|[\s;&|("'])migrate\s+schema\b`)
	noAutoMigrateForceShellRE = regexp.MustCompile(`(^|[\s;&|("'])migrate(\s+-\S+)*?\s+--force(=true)?(\s|$|[;&|)"'])`)
	noAutoMigrateEnvShellRE   = regexp.MustCompile(`\bBD_ALLOW(_REMOTE)?_MIGRATE=`)
	noAutoMigrateSayRE        = regexp.MustCompile(`^(echo|printf|log|warn|info|die|fail)\s`)
)

// noAutoMigrateShellRuns reports whether a shell command line runs a bd
// migration: `migrate schema`, or a `migrate` whose only arguments up to a
// --force are flags.
func noAutoMigrateShellRuns(line string) (string, bool) {
	switch {
	case noAutoMigrateShellRE.MatchString(line):
		return "runs `migrate schema`", true
	case noAutoMigrateForceShellRE.MatchString(line):
		return "runs `migrate --force`", true
	}
	return "", false
}

// noAutoMigrateSayOnly reports whether a shell line only prints guidance: it
// starts with echo, printf or a logging helper, and runs nothing else. A
// command after an unquoted ;, | or &&, or inside a $( ) or backtick command
// substitution (which runs inside double quotes too), still runs.
func noAutoMigrateSayOnly(line string) bool {
	if !noAutoMigrateSayRE.MatchString(line) {
		return false
	}
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '`' || (c == '$' && i+1 < len(line) && line[i+1] == '('):
			return false
		case quote == '"':
			if c == '"' {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ';' || c == '|':
			return false
		case c == '&' && i+1 < len(line) && line[i+1] == '&':
			return false
		}
	}
	return true
}

// noAutoMigrateTextFindings scans a script, formula, prompt or other shipped
// text file line by line.
func noAutoMigrateTextFindings(rel string, data []byte) []string {
	if strings.IndexByte(string(data), 0) >= 0 {
		return nil // binary
	}
	var out []string
	for i, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || noAutoMigrateSayOnly(trimmed) {
			continue
		}
		if what, runs := noAutoMigrateShellRuns(trimmed); runs {
			out = append(out, rel+":"+strconv.Itoa(i+1)+": "+what+": "+trimmed)
		}
		if noAutoMigrateEnvShellRE.MatchString(trimmed) {
			out = append(out, rel+":"+strconv.Itoa(i+1)+": sets a bd migration consent variable: "+trimmed)
		}
	}
	return out
}

// TestNoAutoMigrateGuardHasTeeth pins what the guard catches and what it lets
// through, so a weakened detector fails here rather than passing a backport.
func TestNoAutoMigrateGuardHasTeeth(t *testing.T) {
	goCases := []struct {
		name string
		src  string
		want int
	}{
		{"argv to a bd runner", `runBdScopeCommand(city, scope, "migrate", "schema")`, 1},
		{"argv with --force", `exec.Command(bdPath, "migrate", "schema", "--force")`, 1},
		{"argv slice", `args := []string{"migrate", "schema"}; _ = args`, 1},
		{"argv via constants", `const verb = "mig" + "rate"; const sub = "schema"; run(verb, sub)`, 1},
		{"append", `args = append(args, "migrate", "schema")`, 1},
		{"forced bare migrate", `exec.Command(bdPath, "migrate", "--force")`, 1},
		{"forced migrate after flags", `run("migrate", "--json", "--force")`, 1},
		{"shell -c", `exec.Command("sh", "-c", "cd $d && bd migrate schema")`, 1},
		{"shell -c built by Sprintf", `exec.Command("sh", "-c", fmt.Sprintf("cd %s && bd migrate schema", dir))`, 1},
		{"shell -c forced migrate", `exec.Command("sh", "-c", fmt.Sprintf("%s migrate --force", bd))`, 1},
		{"shell -c consent", `exec.Command("sh", "-c", "cd $d && BD_ALLOW_MIGRATE=1 bd list")`, 1},
		{"environ entry", `cmd.Env = append(cmd.Env, "BD_ALLOW_MIGRATE=1")`, 1},
		{"os.Setenv", `os.Setenv("BD_ALLOW_REMOTE_MIGRATE", "1")`, 1},
		{"env map literal", `env := map[string]string{"BD_ALLOW_MIGRATE": "1"}; _ = env`, 1},
		{"env map write", `env["BD_ALLOW_REMOTE_MIGRATE"] = "1"`, 1},
		{"consent name as a value", `keys := []string{"BD_ALLOW_MIGRATE"}; _ = keys`, 1},
		{"consent constant built by concatenation", `const k = "BD_ALLOW_" + "MIGRATE"; _ = k`, 1},
		{"migrate-proxied verb", `runBdScopeCommand(city, scope, "migrate", "from-server-to-proxied-server")`, 0},
		{"forced migrate-proxied verb", `run("migrate", "from-server-to-proxied-server", "--force")`, 0},
		{"guidance text", `fmt.Fprintf(w, "run %s in %s", "bd migrate schema", dir)`, 0},
		{"guidance sentence", `msg := "back up first, then run ` + "`bd migrate schema`" + ` in each scope"; _ = msg`, 0},
		{"reading the variable", `v := os.Getenv("BD_ALLOW_MIGRATE"); _ = v`, 0},
		{"looking the variable up", `_, set := os.LookupEnv("BD_ALLOW_REMOTE_MIGRATE"); _ = set`, 0},
		{"schema alone", `run("schema", "migrate")`, 0},
	}
	for _, tc := range goCases {
		t.Run("go/"+tc.name, func(t *testing.T) {
			src := "package p\nfunc f() {\n" + tc.src + "\n}\n"
			got := noAutoMigrateTeethFindings(t, map[string]string{"p/x.go": src})
			if len(got) != tc.want {
				t.Fatalf("findings = %d %q, want %d\n%s", len(got), got, tc.want, src)
			}
		})
	}
	// Constants declared in another file or package, as main's backports
	// would declare them. want lists each finding's file:line.
	treeCases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name: "main's #7214 consent key through a package-qualified constant",
			files: map[string]string{
				"internal/beads/native_dolt_store.go": "package beads\n\nconst BDAllowRemoteMigrateEnvKey = \"BD_ALLOW_REMOTE_MIGRATE\"\n",
				"cmd/gc/bd_env.go": "package main\n\nimport \"example.com/m/internal/beads\"\n\nfunc scopeEnv(env map[string]string) {\n" +
					"\tenv[beads.BDAllowRemoteMigrateEnvKey] = \"1\"\n\tdelete(env, beads.BDAllowRemoteMigrateEnvKey)\n}\n",
			},
			want: []string{"cmd/gc/bd_env.go:6", "internal/beads/native_dolt_store.go:3"},
		},
		{
			name: "consent key through a renamed import",
			files: map[string]string{
				"internal/beads/keys.go": "package beads\n\nconst AllowMigrate = \"BD_ALLOW_MIGRATE\"\n",
				"cmd/gc/env.go":          "package main\n\nimport b \"example.com/m/internal/beads\"\n\nfunc f() { os.Setenv(b.AllowMigrate, \"1\") }\n",
			},
			want: []string{"cmd/gc/env.go:5", "internal/beads/keys.go:3"},
		},
		{
			name: "consent key read through os.Getenv still names it at its declaration",
			files: map[string]string{
				"internal/beads/keys.go": "package beads\n\nconst AllowMigrate = \"BD_ALLOW_MIGRATE\"\n",
				"cmd/gc/env.go":          "package main\n\nimport \"example.com/m/internal/beads\"\n\nfunc f() string { return os.Getenv(beads.AllowMigrate) }\n",
			},
			want: []string{"internal/beads/keys.go:3"},
		},
		{
			name: "argv constants in a sibling file",
			files: map[string]string{
				"cmd/gc/verbs.go": "package main\n\nconst probeBdMigrateVerb = \"migrate\"\nconst probeBdSchemaVerb = \"schema\"\n",
				"cmd/gc/run.go":   "package main\n\nfunc f() {\n\trunBdScopeCommand(cityPath, scopeRoot, probeBdMigrateVerb, probeBdSchemaVerb)\n}\n",
			},
			want: []string{"cmd/gc/run.go:4"},
		},
		{
			name: "argv constants in another package",
			files: map[string]string{
				"internal/bdverbs/verbs.go": "package bdverbs\n\nconst Migrate = \"migrate\"\nconst Force = \"--\" + \"force\"\n",
				"cmd/gc/run.go":             "package main\n\nimport \"example.com/m/internal/bdverbs\"\n\nfunc f() {\n\texec.Command(bd, bdverbs.Migrate, bdverbs.Force)\n}\n",
			},
			want: []string{"cmd/gc/run.go:6"},
		},
		{
			name: "same-named constant in an unimported package does not resolve",
			files: map[string]string{
				"internal/other/verbs.go": "package other\n\nconst Schema = \"schema\"\n",
				"cmd/gc/run.go":           "package main\n\nfunc f() { run(\"migrate\", other.Schema) }\n",
			},
			want: nil,
		},
	}
	for _, tc := range treeCases {
		t.Run("tree/"+tc.name, func(t *testing.T) {
			got := noAutoMigrateTeethFindings(t, tc.files)
			var sites []string
			for _, finding := range got {
				parts := strings.SplitN(finding, ":", 3)
				sites = append(sites, parts[0]+":"+parts[1])
			}
			if strings.Join(sites, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("finding sites = %q, want %q\nfindings: %q", sites, tc.want, got)
			}
		})
	}
	textCases := []struct {
		name string
		line string
		want int
	}{
		{"bare", `bd migrate schema`, 1},
		{"bd bin", `"$BD_BIN" migrate schema --force >/dev/null`, 1},
		{"chained", `cd "$scope" && bd migrate schema || true`, 1},
		{"in a function", `  run_bd migrate schema`, 1},
		{"gascity#7265's pack step", `    if ! out=$(run_bd_pinned "$dir" migrate schema --quiet 8>&- 2>&1); then`, 1},
		{"forced bare migrate", `"$BD_BIN" migrate --force`, 1},
		{"forced migrate after flags", `bd migrate --json --force`, 1},
		{"after an echo", `echo "starting migration"; bd migrate schema`, 1},
		{"piped from an echo", `echo y | "$BD_BIN" migrate schema`, 1},
		{"in a printf substitution", `printf "%s\n" "$(bd migrate schema)"`, 1},
		{"log= assignment", `log=$(run_bd_pinned "$dir" migrate schema --quiet 8>&- 2>&1)`, 1},
		{"consent export", `export BD_ALLOW_MIGRATE=1`, 1},
		{"consent prefix", `BD_ALLOW_REMOTE_MIGRATE=1 bd list`, 1},
		{"comment", `# operators run bd migrate schema by hand`, 0},
		{"echo guidance", `echo "run bd migrate schema in $scope" >&2`, 0},
		{"guidance with a quoted ;", `echo "back up; then run bd migrate schema" >&2`, 0},
		{"single-quoted substitution", `info 'run $(bd migrate schema) by hand'`, 0},
		{"proxied migrate", `bd migrate from-server-to-proxied-server`, 0},
		{"forced proxied migrate", `bd migrate from-server-to-proxied-server --force`, 0},
		{"gc storage migrate", `gc storage migrate --from-work`, 0},
		{"unrelated", `bd list --json`, 0},
	}
	for _, tc := range textCases {
		t.Run("text/"+tc.name, func(t *testing.T) {
			got := noAutoMigrateTextFindings("x.sh", []byte("#!/bin/sh\n"+tc.line+"\n"))
			if len(got) != tc.want {
				t.Fatalf("findings = %d %q, want %d for %q", len(got), got, tc.want, tc.line)
			}
		})
	}
	for dir, skip := range map[string]bool{
		"testdata": true, "node_modules": true, ".git": true, ".gc": true, ".beads": true,
		".codex": false, ".github": false, ".claude": false, "scripts": false,
	} {
		if got := noAutoMigrateSkipDir(dir); got != skip {
			t.Errorf("noAutoMigrateSkipDir(%q) = %v, want %v", dir, got, skip)
		}
	}
}

// noAutoMigrateTeethFindings runs the Go detector over a synthetic module,
// example.com/m, made of files keyed by path from its root.
func noAutoMigrateTeethFindings(t *testing.T, files map[string]string) []string {
	t.Helper()
	srcs := make(map[string][]byte, len(files))
	for rel, src := range files {
		srcs[rel] = []byte(src)
	}
	var out []string
	for _, f := range newNoAutoMigrateGoTree(t, "example.com/m", srcs).findings() {
		out = append(out, f.String())
	}
	sort.Strings(out)
	return out
}
