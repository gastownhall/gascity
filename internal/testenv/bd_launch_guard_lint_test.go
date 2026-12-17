package testenv_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testenv"
)

// The bd recursion fuse (ga-kihcmff, incident ga-2t6u9dy): every Go function
// that launches a bd binary calls beads.GuardBdLaunch, which stamps the
// GC_BD_DEPTH counter on the child and refuses at a fixed bound. This lint
// keeps a new launch site from silently skipping the fuse.
//
// The scan is deliberately syntactic. A function counts as a bd launch when it
// starts a subprocess and mentions bd by the string literal "bd" or by an
// identifier that spells bd as a word (bdPath, execBd, customTypesBDCommand,
// BD_BIN). It must then call GuardBdLaunch somewhere in its body. A subprocess
// start is a call to exec.Command or exec.CommandContext, or to a name the
// package binds to one at package level (var run = exec.CommandContext). A
// function is a func declaration or a package-level var holding a func
// literal (var run = func(...) { ... }), which is how the test seams are
// written. The scan cannot see that the guard call precedes the launch or that
// the stamped env reaches it: the per-seam behavior tests own that. Launches
// whose binary arrives under an unrelated name (a bare bin, name or path
// parameter) are covered by the required-sites census below, not by the
// heuristic.

// bdWord matches an identifier that spells bd as a word: a bd prefix, or
// Bd/BD inside a camel-case name, followed by an uppercase letter, an
// underscore, a digit or the end of the name. "dbDir" and "Add" do not match.
var bdWord = regexp.MustCompile(`(^bd|Bd|BD)([A-Z_0-9]|$)`)

// bdLaunchFunc is one function that starts a subprocess.
type bdLaunchFunc struct {
	Name    string // "Recv.method" or "func"
	BdIsh   bool   // names bd as a literal or a word identifier
	Guarded bool   // calls GuardBdLaunch
}

// isExecStart reports whether call starts a subprocess: exec.Command,
// exec.CommandContext, or a package-level name bound to one of them.
func isExecStart(call *ast.CallExpr, aliases map[string]bool) bool {
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		pkg, ok := fun.X.(*ast.Ident)
		return ok && pkg.Name == "exec" && (fun.Sel.Name == "Command" || fun.Sel.Name == "CommandContext")
	case *ast.Ident:
		return aliases[fun.Name]
	}
	return false
}

// execStartExpr reports whether e is the exec.Command or exec.CommandContext
// function value itself, not a call of it.
func execStartExpr(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext")
}

// collectLaunchAliases returns the package-level names that files bind to
// exec.Command or exec.CommandContext (var run = exec.CommandContext).
func collectLaunchAliases(files ...*ast.File) map[string]bool {
	out := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, v := range vs.Values {
					if i < len(vs.Names) && execStartExpr(v) {
						out[vs.Names[i].Name] = true
					}
				}
			}
		}
	}
	return out
}

// scanNode inspects one function body and reports what it does.
func scanNode(name string, root ast.Node, aliases map[string]bool) (bdLaunchFunc, bool) {
	f := bdLaunchFunc{Name: name}
	launches := false
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING && (x.Value == `"bd"` || x.Value == "`bd`") {
				f.BdIsh = true
			}
		case *ast.Ident:
			if bdWord.MatchString(x.Name) {
				f.BdIsh = true
			}
		case *ast.CallExpr:
			if isExecStart(x, aliases) {
				launches = true
			}
			switch fun := x.Fun.(type) {
			case *ast.SelectorExpr:
				if fun.Sel.Name == "GuardBdLaunch" {
					f.Guarded = true
				}
			case *ast.Ident:
				if fun.Name == "GuardBdLaunch" {
					f.Guarded = true
				}
			}
		}
		return true
	})
	return f, launches
}

// scanLaunchFuncs returns the functions of file that start a subprocess:
// func declarations and package-level vars holding a func literal. aliases
// holds the package's names bound to exec.Command or exec.CommandContext
// (collectLaunchAliases).
func scanLaunchFuncs(file *ast.File, aliases map[string]bool) []bdLaunchFunc {
	var out []bdLaunchFunc
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				t := d.Recv.List[0].Type
				if star, ok := t.(*ast.StarExpr); ok {
					t = star.X
				}
				if id, ok := t.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			if f, launches := scanNode(name, d, aliases); launches {
				out = append(out, f)
			}
		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, v := range vs.Values {
					lit, ok := v.(*ast.FuncLit)
					if !ok || i >= len(vs.Names) {
						continue
					}
					if f, launches := scanNode(vs.Names[i].Name, lit, aliases); launches {
						out = append(out, f)
					}
				}
			}
		}
	}
	return out
}

// bdLaunchExemption lets a launch the heuristic flags stay unguarded, for a
// stated reason and only until a date, so an exemption cannot outlive the
// reason for it. Empty today: every bd launch is guarded.
type bdLaunchExemption struct {
	Reason  string
	Expires time.Time
}

var bdLaunchExemptions = map[string]bdLaunchExemption{}

// requiredBdLaunchSites are the launches of a bd binary that the heuristic
// cannot see, because the binary reaches them under a name that does not
// spell bd (probeBinaryVersion's path, dashboardbff's command argument), plus
// the launches the fuse's census named. Every one must exist and be guarded.
var requiredBdLaunchSites = []string{
	"cmd/gc/bd_inventory_trust.go:bdGuardRead",
	"cmd/gc/bd_inventory_trust.go:bdHelpRunnerFor",
	"cmd/gc/bd_schema_gap.go:bdVersionLine",
	"cmd/gc/cmd_agent_script.go:runAgentScriptCommandInStore",
	"cmd/gc/cmd_bd.go:doBd",
	"cmd/gc/cmd_bd_show_watch.go:bdWatchRunner.run",
	"cmd/gc/init_provider_readiness.go:runVersionProbe",
	"cmd/gc/provider_owned_native_windows.go:nativeBdProvider.ensureProjectIdentity",
	"cmd/gc/provider_owned_native_windows.go:nativeBdProvider.runBd",
	"internal/api/dashboardbff/exec.go:execRunner.run",
	"internal/beads/bdstore.go:execCommandRunner",
	"internal/beads/bdstore.go:execPurge",
	"internal/beads/binary_versions.go:probeBinaryVersion",
	"internal/doctor/checks_custom_types.go:customTypesBDCommand",
	"internal/doctor/checks_dolt_local_only.go:removeDoltRemote",
	"internal/doctor/checks_proxied_backup_coverage.go:readBdBackupStatus",
}

// bdLaunchViolations compares the launch functions found per file
// (key "rel/path.go") with the rules and returns one message per violation.
func bdLaunchViolations(found map[string][]bdLaunchFunc, now time.Time) []string {
	var out []string
	used := map[string]bool{}
	for path, funcs := range found {
		for _, f := range funcs {
			if !f.BdIsh || f.Guarded {
				continue
			}
			key := path + ":" + f.Name
			if ex, ok := bdLaunchExemptions[key]; ok {
				used[key] = true
				if !now.Before(ex.Expires) {
					out = append(out, key+": exemption expired "+ex.Expires.Format("2006-01-02")+" ("+ex.Reason+"); guard the launch")
				}
				continue
			}
			out = append(out, key+": launches a bd binary without calling GuardBdLaunch; route it through the internal/beads depth guard (ga-kihcmff)")
		}
	}
	for key := range bdLaunchExemptions {
		if !used[key] {
			out = append(out, key+": stale exemption, no unguarded bd launch matches it; delete it")
		}
	}
	for _, key := range requiredBdLaunchSites {
		path, name, _ := strings.Cut(key, ":")
		var site *bdLaunchFunc
		for i := range found[path] {
			if found[path][i].Name == name {
				site = &found[path][i]
			}
		}
		switch {
		case site == nil:
			out = append(out, key+": required bd launch site not found; if it moved, update requiredBdLaunchSites")
		case !site.Guarded:
			out = append(out, key+": required bd launch site does not call GuardBdLaunch")
		}
	}
	sort.Strings(out)
	return out
}

// scanSources scans in-memory sources as one package, the way the walk below
// scans a directory, and returns the launch functions of all of them. The
// fixtures write CMD( for the exec package's Command call so that no literal
// subprocess launch of bd appears in this file: internal/beads/bdboundary
// greps test files for one.
func scanSources(t *testing.T, srcs ...string) []bdLaunchFunc {
	t.Helper()
	var files []*ast.File
	for _, src := range srcs {
		src = strings.ReplaceAll(src, "CMD(", "exec.Command(")
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	aliases := collectLaunchAliases(files...)
	var out []bdLaunchFunc
	for _, file := range files {
		out = append(out, scanLaunchFuncs(file, aliases)...)
	}
	return out
}

// scanSource scans one in-memory source file.
func scanSource(t *testing.T, src string) []bdLaunchFunc {
	t.Helper()
	return scanSources(t, src)
}

// TestBdLaunchSitesUseDepthGuard fails when a Go function launches a bd binary
// without calling beads.GuardBdLaunch.
func TestBdLaunchSitesUseDepthGuard(t *testing.T) {
	root := repoRoot(t)
	found := map[string][]bdLaunchFunc{}
	parsed := map[string]*ast.File{} // "rel/path.go" -> syntax
	scanned := 0
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if skipRepoLintDir(path, root, d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			scanned++
			rel, _ := filepath.Rel(root, path)
			parsed[filepath.ToSlash(rel)] = file
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
	// A launch alias is package-wide: bind it in one file, call it in another.
	byDir := map[string][]*ast.File{}
	for rel, file := range parsed {
		byDir[filepath.Dir(rel)] = append(byDir[filepath.Dir(rel)], file)
	}
	for rel, file := range parsed {
		if funcs := scanLaunchFuncs(file, collectLaunchAliases(byDir[filepath.Dir(rel)]...)); len(funcs) > 0 {
			found[rel] = funcs
		}
	}
	// An empty or broken walk must not pass as "nothing launches bd".
	if scanned < 200 {
		t.Fatalf("scanned only %d Go files under cmd/ and internal/, want the whole tree", scanned)
	}
	if v := bdLaunchViolations(found, time.Now()); len(v) > 0 {
		t.Fatalf("bd launch sites out of line with the recursion fuse:\n  %s", strings.Join(v, "\n  "))
	}
}

func TestBdLaunchScanClassifiesSources(t *testing.T) {
	cases := []struct {
		name        string
		src         string
		wantBdIsh   bool
		wantGuarded bool
	}{
		{"literal bd, unguarded", `package p
import "os/exec"
func Run() { CMD("bd", "list").Run() }`, true, false},
		{"bd identifier, guarded", `package p
import ("os/exec"; "x/beads")
func Run(bdPath string) { env, _ := beads.GuardBdLaunch(bdPath, nil); c := CMD(bdPath); c.Env = env }`, true, true},
		{"camel-case BD identifier", `package p
import "os/exec"
func customTypesBDCommand(bin string) { CMD(bin) }`, true, false},
		{"dbDir is not bd", `package p
import "os/exec"
func Sync(dbDir string) { CMD("dolt", dbDir) }`, false, false},
		{"Add is not bd", `package p
import "os/exec"
func Add() { CMD("git", "add") }`, false, false},
		{"bare call guarded", `package p
import "os/exec"
func Run() { GuardBdLaunch("bd", nil); CMD("bd") }`, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			funcs := scanSource(t, c.src)
			if len(funcs) != 1 {
				t.Fatalf("found %d launch funcs, want 1", len(funcs))
			}
			if funcs[0].BdIsh != c.wantBdIsh || funcs[0].Guarded != c.wantGuarded {
				t.Fatalf("got bdIsh=%v guarded=%v, want bdIsh=%v guarded=%v", funcs[0].BdIsh, funcs[0].Guarded, c.wantBdIsh, c.wantGuarded)
			}
		})
	}
	t.Run("methods are named with their receiver", func(t *testing.T) {
		funcs := scanSource(t, `package p
import "os/exec"
type R struct{}
func (r *R) run() { CMD("bd") }`)
		if len(funcs) != 1 || funcs[0].Name != "R.run" {
			t.Fatalf("got %+v, want one func named R.run", funcs)
		}
	})
	t.Run("a package-level var holding a func literal is a function", func(t *testing.T) {
		funcs := scanSource(t, `package p
import "os/exec"
var runBD = func(bin string) error { return CMD(bin, "bd").Run() }`)
		if len(funcs) != 1 || funcs[0].Name != "runBD" || !funcs[0].BdIsh || funcs[0].Guarded {
			t.Fatalf("got %+v, want one unguarded bd-ish func named runBD", funcs)
		}
	})
	t.Run("a guarded package-level func literal is guarded", func(t *testing.T) {
		funcs := scanSource(t, `package p
import ("os/exec"; "x/beads")
var runBD = func(bdPath string) error { env, _ := beads.GuardBdLaunch(bdPath, nil); c := CMD(bdPath); c.Env = env; return c.Run() }`)
		if len(funcs) != 1 || !funcs[0].Guarded {
			t.Fatalf("got %+v, want one guarded func", funcs)
		}
	})
	t.Run("a launch through an alias bound in another file counts", func(t *testing.T) {
		funcs := scanSources(t, `package p
import "os/exec"
var versionCommand = exec.CommandContext`, `package p
func bdVersionLine(bdPath string) { versionCommand(nil, bdPath, "version").Output() }`)
		if len(funcs) != 1 || funcs[0].Name != "bdVersionLine" || !funcs[0].BdIsh || funcs[0].Guarded {
			t.Fatalf("got %+v, want one unguarded bd-ish func named bdVersionLine", funcs)
		}
	})
	t.Run("an alias is not a launch until a function calls it", func(t *testing.T) {
		if funcs := scanSource(t, "package p\nimport \"os/exec\"\nvar versionCommand = exec.CommandContext\nvar bdName = \"bd\""); len(funcs) != 0 {
			t.Fatalf("got %+v, want none", funcs)
		}
	})
	t.Run("a function that launches nothing is not listed", func(t *testing.T) {
		if funcs := scanSource(t, "package p\nfunc F() string { return \"bd\" }"); len(funcs) != 0 {
			t.Fatalf("got %+v, want none", funcs)
		}
	})
}

func TestBdLaunchViolationRules(t *testing.T) {
	// withRequired returns found plus every required site, guarded, so a case
	// can isolate the rule it tests.
	withRequired := func(found map[string][]bdLaunchFunc) map[string][]bdLaunchFunc {
		for _, key := range requiredBdLaunchSites {
			path, name, _ := strings.Cut(key, ":")
			found[path] = append(found[path], bdLaunchFunc{Name: name, BdIsh: true, Guarded: true})
		}
		return found
	}
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)

	t.Run("clean tree passes", func(t *testing.T) {
		if v := bdLaunchViolations(withRequired(map[string][]bdLaunchFunc{}), now); len(v) != 0 {
			t.Fatalf("violations = %v, want none", v)
		}
	})
	t.Run("an unguarded bd launch fails", func(t *testing.T) {
		found := withRequired(map[string][]bdLaunchFunc{})
		found["internal/x/x.go"] = []bdLaunchFunc{{Name: "RunBD", BdIsh: true}}
		v := bdLaunchViolations(found, now)
		if len(v) != 1 || !strings.Contains(v[0], "internal/x/x.go:RunBD") {
			t.Fatalf("violations = %v, want exactly the unguarded RunBD", v)
		}
	})
	t.Run("an unguarded non-bd launch passes", func(t *testing.T) {
		found := withRequired(map[string][]bdLaunchFunc{})
		found["internal/x/x.go"] = []bdLaunchFunc{{Name: "RunGit"}}
		if v := bdLaunchViolations(found, now); len(v) != 0 {
			t.Fatalf("violations = %v, want none", v)
		}
	})
	t.Run("a missing required site fails", func(t *testing.T) {
		v := bdLaunchViolations(map[string][]bdLaunchFunc{}, now)
		if len(v) != len(requiredBdLaunchSites) {
			t.Fatalf("got %d violations, want one per required site (%d): %v", len(v), len(requiredBdLaunchSites), v)
		}
	})
	t.Run("an unguarded required site fails", func(t *testing.T) {
		found := withRequired(map[string][]bdLaunchFunc{})
		path, name, _ := strings.Cut(requiredBdLaunchSites[0], ":")
		for i := range found[path] {
			if found[path][i].Name == name {
				found[path][i].Guarded = false
			}
		}
		if v := bdLaunchViolations(found, now); len(v) == 0 {
			t.Fatal("an unguarded required site passed")
		}
	})
	t.Run("exemptions", func(t *testing.T) {
		old := bdLaunchExemptions
		t.Cleanup(func() { bdLaunchExemptions = old })
		found := withRequired(map[string][]bdLaunchFunc{})
		found["internal/x/x.go"] = []bdLaunchFunc{{Name: "RunBD", BdIsh: true}}

		bdLaunchExemptions = map[string]bdLaunchExemption{"internal/x/x.go:RunBD": {Reason: "test", Expires: now.Add(24 * time.Hour)}}
		if v := bdLaunchViolations(found, now); len(v) != 0 {
			t.Errorf("a live exemption still failed: %v", v)
		}
		bdLaunchExemptions = map[string]bdLaunchExemption{"internal/x/x.go:RunBD": {Reason: "test", Expires: now.Add(-24 * time.Hour)}}
		if v := bdLaunchViolations(found, now); len(v) != 1 || !strings.Contains(v[0], "expired") {
			t.Errorf("an expired exemption: violations = %v, want one naming the expiry", v)
		}
		bdLaunchExemptions = map[string]bdLaunchExemption{"internal/gone/gone.go:Old": {Reason: "test", Expires: now.Add(24 * time.Hour)}}
		if v := bdLaunchViolations(withRequired(map[string][]bdLaunchFunc{}), now); len(v) != 1 || !strings.Contains(v[0], "stale") {
			t.Errorf("a stale exemption: violations = %v, want one naming it stale", v)
		}
	})
}

// TestBdDepthEnvIsScrubbedBetweenTests keeps a counter leaked from an agent
// session (itself launched by gc bd) from tripping the fuse inside a test.
func TestBdDepthEnvIsScrubbedBetweenTests(t *testing.T) {
	for _, name := range testenv.LeakVectorVars {
		if name == "GC_BD_DEPTH" {
			return
		}
	}
	t.Fatal("GC_BD_DEPTH is not in testenv.LeakVectorVars; an inherited counter would make bd launches in tests refuse")
}
