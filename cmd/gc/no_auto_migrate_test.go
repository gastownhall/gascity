package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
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
// themselves; neither is on this line, and this guard fails if either, or
// anything like them, is ever backported.
//
// It scans what a release ships: every non-test Go file and every other file
// under cmd/, internal/, pkg/, examples/ and contrib/ (the bundled packs and
// their scripts live under examples/ and internal/bootstrap/packs/). It skips
// _test.go files, testdata/ directories, and the repo's test/ and scripts/
// trees, which are test and CI harnesses: the acceptance split-storage row
// and the bd bridge gate run `bd migrate schema` as the operator would.
//
// What it flags:
//   - Go: "migrate" followed directly by "schema" among a call's arguments or
//     a composite literal's elements (bd's argv form, whatever runs it), a
//     shell -c script that runs `migrate schema`, and setting
//     BD_ALLOW_MIGRATE or BD_ALLOW_REMOTE_MIGRATE, which let bd migrate on
//     open. Constants and string concatenation are resolved. Operator
//     guidance text that names the command ("run `bd migrate schema`") is
//     not flagged: it is one string literal, not an argv.
//   - Every other file: a `migrate schema` command or a BD_ALLOW_*MIGRATE=
//     assignment on a line that is not a # comment or an echo/printf.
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

func TestNoShippedCodeRunsBDMigrateSchema(t *testing.T) {
	root := repoRootForLint(t)
	var findings []string
	scanned := map[string]bool{}
	goFiles := 0
	for _, top := range noAutoMigrateShippedRoots {
		dir := filepath.Join(root, top)
		if _, err := os.Stat(dir); err != nil {
			if top == "pkg" || top == "contrib" {
				continue
			}
			t.Fatalf("shipped root %s: %v", top, err)
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if path != dir && (name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(name, "_test.go") || name == "BUILD.bazel" {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			scanned[rel] = true
			var got []string
			if strings.HasSuffix(name, ".go") {
				goFiles++
				got = noAutoMigrateGoFindings(t, rel, data)
			} else {
				got = noAutoMigrateTextFindings(rel, data)
			}
			if _, ok := noAutoMigrateAllowed[rel]; ok {
				return nil
			}
			findings = append(findings, got...)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
	for _, s := range noAutoMigrateSentinels {
		if !scanned[s] {
			t.Errorf("sentinel %s was not scanned; the walk is broken (scanned %d files)", s, len(scanned))
		}
	}
	if goFiles < 200 {
		t.Errorf("scanned only %d non-test Go files; the walk is broken", goFiles)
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

// noAutoMigrateGoFindings parses one Go file and reports each place it runs
// `bd migrate schema` or sets a bd migration consent variable.
func noAutoMigrateGoFindings(t *testing.T, rel string, src []byte) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	consts := map[string]string{}
	// Two passes so a constant built from another, in either order, resolves.
	for range 2 {
		ast.Inspect(file, func(n ast.Node) bool {
			decl, ok := n.(*ast.GenDecl)
			if !ok || decl.Tok != token.CONST {
				return true
			}
			for _, spec := range decl.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						if v, ok := noAutoMigrateString(vs.Values[i], consts); ok {
							consts[name.Name] = v
						}
					}
				}
			}
			return true
		})
	}
	var out []string
	report := func(pos token.Pos, what string) {
		p := fset.Position(pos)
		out = append(out, rel+":"+strconv.Itoa(p.Line)+": "+what)
	}
	checkSeq := func(exprs []ast.Expr) {
		for i, e := range exprs {
			v, ok := noAutoMigrateString(e, consts)
			if !ok {
				continue
			}
			if v == "migrate" && i+1 < len(exprs) {
				if next, ok := noAutoMigrateString(exprs[i+1], consts); ok && next == "schema" {
					report(e.Pos(), `runs bd "migrate", "schema"`)
				}
			}
			if i > 0 && noAutoMigrateShellRE.MatchString(v) {
				if prev, ok := noAutoMigrateString(exprs[i-1], consts); ok && prev == "-c" {
					report(e.Pos(), "runs `migrate schema` in a shell -c script")
				}
			}
			if name, ok := noAutoMigrateEnvAssignment(v); ok {
				report(e.Pos(), "sets "+name+" (lets bd migrate on open)")
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			checkSeq(n.Args)
			if len(n.Args) >= 1 && noAutoMigrateIsSetter(n.Fun) {
				if v, ok := noAutoMigrateString(n.Args[0], consts); ok && noAutoMigrateIsEnvName(v) {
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
				if k, ok := noAutoMigrateString(kv.Key, consts); ok && noAutoMigrateIsEnvName(k) {
					report(kv.Key.Pos(), "sets "+k+" (lets bd migrate on open)")
				}
			}
			checkSeq(plain)
		case *ast.AssignStmt:
			// env["BD_ALLOW_MIGRATE"] = "1"
			for _, lhs := range n.Lhs {
				if idx, ok := lhs.(*ast.IndexExpr); ok {
					if k, ok := noAutoMigrateString(idx.Index, consts); ok && noAutoMigrateIsEnvName(k) {
						report(idx.Index.Pos(), "sets "+k+" (lets bd migrate on open)")
					}
				}
			}
		}
		return true
	})
	return out
}

// noAutoMigrateString evaluates a string literal, a constant of this file,
// or a + concatenation of those.
func noAutoMigrateString(e ast.Expr, consts map[string]string) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(e.Value)
		return v, err == nil
	case *ast.Ident:
		v, ok := consts[e.Name]
		return v, ok
	case *ast.ParenExpr:
		return noAutoMigrateString(e.X, consts)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, ok := noAutoMigrateString(e.X, consts)
		if !ok {
			return "", false
		}
		r, ok := noAutoMigrateString(e.Y, consts)
		return l + r, ok
	}
	return "", false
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
	noAutoMigrateShellRE    = regexp.MustCompile(`(^|[\s;&|("'])migrate\s+schema\b`)
	noAutoMigrateEnvShellRE = regexp.MustCompile(`\bBD_ALLOW(_REMOTE)?_MIGRATE=`)
	noAutoMigrateSayRE      = regexp.MustCompile(`^(echo|printf|log|warn|info|die|fail)\b`)
)

// noAutoMigrateTextFindings scans a script, formula, prompt or other shipped
// text file line by line.
func noAutoMigrateTextFindings(rel string, data []byte) []string {
	if strings.IndexByte(string(data), 0) >= 0 {
		return nil // binary
	}
	var out []string
	for i, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || noAutoMigrateSayRE.MatchString(trimmed) {
			continue
		}
		if noAutoMigrateShellRE.MatchString(trimmed) {
			out = append(out, rel+":"+strconv.Itoa(i+1)+": runs `migrate schema`: "+trimmed)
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
		{"shell -c", `exec.Command("sh", "-c", "cd $d && bd migrate schema")`, 1},
		{"environ entry", `cmd.Env = append(cmd.Env, "BD_ALLOW_MIGRATE=1")`, 1},
		{"os.Setenv", `os.Setenv("BD_ALLOW_REMOTE_MIGRATE", "1")`, 1},
		{"env map literal", `env := map[string]string{"BD_ALLOW_MIGRATE": "1"}; _ = env`, 1},
		{"env map write", `env["BD_ALLOW_REMOTE_MIGRATE"] = "1"`, 1},
		{"migrate-proxied verb", `runBdScopeCommand(city, scope, "migrate", "from-server-to-proxied-server")`, 0},
		{"guidance text", `fmt.Fprintf(w, "run %s in %s", "bd migrate schema", dir)`, 0},
		{"guidance sentence", `msg := "back up first, then run ` + "`bd migrate schema`" + ` in each scope"; _ = msg`, 0},
		{"reading the variable", `v := os.Getenv("BD_ALLOW_MIGRATE"); _ = v`, 0},
		{"schema alone", `run("schema", "migrate")`, 0},
	}
	for _, tc := range goCases {
		t.Run("go/"+tc.name, func(t *testing.T) {
			src := "package p\nfunc f() {\n" + tc.src + "\n}\n"
			got := noAutoMigrateGoFindings(t, "x.go", []byte(src))
			if len(got) != tc.want {
				t.Fatalf("findings = %d %q, want %d\n%s", len(got), got, tc.want, src)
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
		{"consent export", `export BD_ALLOW_MIGRATE=1`, 1},
		{"consent prefix", `BD_ALLOW_REMOTE_MIGRATE=1 bd list`, 1},
		{"comment", `# operators run bd migrate schema by hand`, 0},
		{"echo guidance", `echo "run bd migrate schema in $scope" >&2`, 0},
		{"proxied migrate", `bd migrate from-server-to-proxied-server`, 0},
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
}
