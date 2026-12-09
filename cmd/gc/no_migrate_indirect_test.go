package main

import (
	"bytes"
	"context"
	"errors"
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
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/doctor"
)

// gc v1.5.x never migrates a beads store (owner decision D5). These tests
// back the static never-migrate guard with two stronger checks:
//
//   - a runtime census: every process-launch seam gc's bd version guard and
//     store schema gate go through is stubbed, gc start's checks, gc doctor's
//     migration check and the supervisor's range check are driven against a
//     city whose stores bd 1.4 refuses as pending migration (the state most
//     tempting to "fix"), and no launch may carry a migrate verb or a bd
//     migration consent variable, however the argv or env was built;
//   - a static scan for the indirect forms an argv-shaped scan misses: a
//     command string split into argv (strings.Fields(bdMigrateSchemaCommand)),
//     a shell -c script assembled with fmt.Sprintf or a package constant, and
//     a consent variable built by formatting or joining ("%s=1",
//     BD_ALLOW_MIGRATE). Constants resolve across every file of a package.

// noMigrateConsentEnv are bd's migration consent variables.
var noMigrateConsentEnv = []string{"BD_ALLOW_MIGRATE", "BD_ALLOW_REMOTE_MIGRATE"}

type noMigrateLaunch struct {
	argv []string
	env  map[string]string
}

type noMigrateCensus struct {
	mu       sync.Mutex
	launches []noMigrateLaunch
}

func (c *noMigrateCensus) add(argv []string, env map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.launches = append(c.launches, noMigrateLaunch{argv: argv, env: env})
}

func (c *noMigrateCensus) all() []noMigrateLaunch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]noMigrateLaunch(nil), c.launches...)
}

func TestGuardPathsNeverLaunchAMigration(t *testing.T) {
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
	t.Setenv("GC_BEADS", "bd")
	// No managed Dolt server: the runner's env resolution would otherwise
	// health-check (and start) one through the provider lifecycle. That
	// lifecycle's script is the static scan's to police (gc-beads-bd.sh);
	// this census is about the bd commands themselves.
	t.Setenv("GC_DOLT", "skip")
	t.Setenv(bdVersionGuardEnv, "")
	// No inherited bd pin: the guard checks the bd on PATH, which the version
	// seam below answers.
	t.Setenv("BD_BIN", "")
	// An empty consent variable is no consent; the check below wants none set
	// to a value.
	for _, name := range noMigrateConsentEnv {
		t.Setenv(name, "")
	}

	census := &noMigrateCensus{}
	cityPath := t.TempDir()
	rigPath := filepath.Join(t.TempDir(), "frontend")
	for _, dir := range []string{filepath.Join(cityPath, ".beads"), filepath.Join(rigPath, ".beads")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cityTOML := "[workspace]\nname = \"demo\"\n\n[[rigs]]\nname = \"frontend\"\npath = " + strconv.Quote(rigPath) + "\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seam 1: `<binary> version` (initRunVersion is the only caller of the
	// command seam below it, and its argv is `<binary> version` and the flags
	// it is given) and every other init probe.
	oldLookPath := initLookPath
	initLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	t.Cleanup(func() { initLookPath = oldLookPath })
	oldRunVersion := initRunVersion
	initRunVersion = func(binary string, flags ...string) (string, error) {
		census.add(append([]string{binary, "version"}, flags...), nil)
		switch binary {
		case "bd":
			return "bd version 1.4.0 (Build: release/1.4.0)", nil
		case "dolt":
			return "dolt version 2.8.0", nil
		}
		return binary + " version 1.0.0", nil
	}
	t.Cleanup(func() { initRunVersion = oldRunVersion })
	oldDoltGet := initRunDoltConfigGet
	initRunDoltConfigGet = func(context.Context, string) (string, error) { return "someone", nil }
	t.Cleanup(func() { initRunDoltConfigGet = oldDoltGet })

	// Seam 2: every bd command gc's runners launch. bd 1.4 refuses each store
	// as pending migration.
	reply := func(env map[string]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			census.add(append([]string{name}, args...), env)
			if name == "bd" {
				return nil, errors.New("bd " + strings.Join(args, " ") + ": exit status 1: Error: failed to open database: " + bd14PlainRefusal)
			}
			return nil, nil
		}
	}
	oldExec := beadsExecCommandRunnerWithEnv
	beadsExecCommandRunnerWithEnv = func(env map[string]string) beads.CommandRunner { return reply(env) }
	t.Cleanup(func() { beadsExecCommandRunnerWithEnv = oldExec })
	oldExecNoAmbient := beadsExecCommandRunnerWithEnvWithoutAmbientBeads
	beadsExecCommandRunnerWithEnvWithoutAmbientBeads = func(env map[string]string) beads.CommandRunner { return reply(env) }
	t.Cleanup(func() { beadsExecCommandRunnerWithEnvWithoutAmbientBeads = oldExecNoAmbient })
	// The store schema probe runs bd bound to each read's deadline.
	oldExecCtx := beadsExecCommandRunnerWithEnvContext
	beadsExecCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner { return reply(env) }
	t.Cleanup(func() { beadsExecCommandRunnerWithEnvContext = oldExecCtx })
	oldExecCtxNoAmbient := beadsExecCommandRunnerWithEnvContextWithoutAmbientBeads
	beadsExecCommandRunnerWithEnvContextWithoutAmbientBeads = func(_ context.Context, env map[string]string) beads.CommandRunner { return reply(env) }
	t.Cleanup(func() { beadsExecCommandRunnerWithEnvContextWithoutAmbientBeads = oldExecCtxNoAmbient })
	oldRecover := recoverManagedBDCommand
	recoverManagedBDCommand = func(string) error {
		census.add([]string{"gc-beads-bd", "recover"}, nil)
		return nil
	}
	t.Cleanup(func() { recoverManagedBDCommand = oldRecover })
	oldSleep := bdCommandRetrySleep
	bdCommandRetrySleep = func(time.Duration) {}
	t.Cleanup(func() { bdCommandRetrySleep = oldSleep })

	// Every scope is a bd store; the probe's runner is the real one.
	oldEligible := schemaMigrationScopeEligible
	schemaMigrationScopeEligible = func(string, string) bool { return true }
	t.Cleanup(func() { schemaMigrationScopeEligible = oldEligible })

	// gc start's checks.
	if missing := checkHardDependencies(cityPath); len(missing) != 0 {
		t.Fatalf("missing = %#v, want none for bd 1.4.0 and Dolt 2.8.0", missing)
	}
	var stderr bytes.Buffer
	if !refuseStartForPendingMigration(cityPath, &stderr, false) {
		t.Fatalf("gc start did not refuse a pending migration; the census proves nothing:\n%s", stderr.String())
	}
	// gc doctor's migration check.
	cfg, cfgErr := loadCityConfig(cityPath, &bytes.Buffer{})
	res := newBeadsSchemaMigrationDoctorCheck(cityPath, cfg, cfgErr, nil).Run(&doctor.CheckContext{CityPath: cityPath})
	if res.Status != doctor.StatusError {
		t.Fatalf("doctor = %+v, want the pending-migration error", res)
	}
	// The supervisor's city-start range check.
	if err := supervisorCheckBDRange(cityPath, "demo", &stderr); err != nil {
		t.Fatalf("supervisorCheckBDRange = %v", err)
	}

	launches := census.all()
	counts := 0
	var bad []string
	for _, l := range launches {
		if len(l.argv) > 1 && l.argv[0] == "bd" && l.argv[1] == "count" {
			counts++
		}
		for _, a := range l.argv {
			if strings.Contains(strings.ToLower(a), "migrate") {
				bad = append(bad, "argv "+strings.Join(l.argv, " "))
				break
			}
		}
		for k, v := range l.env {
			for _, name := range noMigrateConsentEnv {
				if k == name || strings.Contains(v, name+"=") {
					bad = append(bad, "env "+k+"="+v+" for "+strings.Join(l.argv, " "))
				}
			}
		}
	}
	for _, name := range noMigrateConsentEnv {
		if v := os.Getenv(name); v != "" {
			bad = append(bad, "process env "+name+"="+v)
		}
	}
	if counts < 4 {
		t.Fatalf("saw %d `bd count` store reads, want the city and rig read by gc start and by doctor (%d launches: %v)", counts, len(launches), launches)
	}
	if len(bad) > 0 {
		t.Fatalf("gc launched a migration or consented to one (owner decision D5):\n  %s", strings.Join(bad, "\n  "))
	}
	if !strings.Contains(stderr.String(), bdMigrateSchemaCommand) {
		t.Fatalf("guidance does not name the operator's command:\n%s", stderr.String())
	}
}

// --- static scan for indirect forms ---

var (
	noMigrateCmdRE       = regexp.MustCompile(`(^|[\s;&|("'` + "`" + `])migrate\s+schema\b`)
	noMigrateAssignRE    = regexp.MustCompile(`\bBD_ALLOW_(REMOTE_)?MIGRATE\s*=`)
	noMigrateNameFmtRE   = regexp.MustCompile(`\bBD_ALLOW_%`)
	noMigrateVerbRE      = regexp.MustCompile(`%[-+# 0-9.*]*[a-zA-Z%]`)
	noMigrateShellFlagRE = regexp.MustCompile(`^-[a-z]*c$`)
)

// noMigrateSplitters turn one command string into an argv.
var noMigrateSplitters = map[string]bool{
	"Fields": true, "FieldsFunc": true, "Split": true, "SplitN": true, "SplitAfter": true, "Split2": true,
}

// noMigrateEnvReaders take a variable name without setting it.
var noMigrateEnvReaders = map[string]bool{"Getenv": true, "LookupEnv": true, "Unsetenv": true}

type noMigrateScanner struct {
	fset   *token.FileSet
	consts map[string]string
	out    []string
}

// value evaluates e as a string: literals, package constants, + concatenation,
// fmt.Sprintf/Sprint with resolvable operands (an unresolved operand becomes
// ""), and strings.Join of a literal slice.
func (s *noMigrateScanner) value(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(e.Value)
		return v, err == nil
	case *ast.Ident:
		v, ok := s.consts[e.Name]
		return v, ok
	case *ast.ParenExpr:
		return s.value(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, lok := s.value(e.X)
		r, rok := s.value(e.Y)
		return l + r, lok || rok
	case *ast.CallExpr:
		fn := noMigrateCallName(e.Fun)
		switch fn {
		case "Sprintf", "Errorf":
			if len(e.Args) == 0 {
				return "", false
			}
			format, ok := s.value(e.Args[0])
			if !ok {
				return "", false
			}
			args := e.Args[1:]
			i := 0
			return noMigrateVerbRE.ReplaceAllStringFunc(format, func(verb string) string {
				if verb == "%%" {
					return "%"
				}
				if i >= len(args) {
					return ""
				}
				v, _ := s.value(args[i])
				i++
				return v
			}), true
		case "Sprint":
			var b strings.Builder
			resolved := false
			for _, a := range e.Args {
				if v, ok := s.value(a); ok {
					b.WriteString(v)
					resolved = true
				}
			}
			return b.String(), resolved
		case "Join":
			if len(e.Args) != 2 {
				return "", false
			}
			lit, ok := e.Args[0].(*ast.CompositeLit)
			if !ok {
				return "", false
			}
			sep, _ := s.value(e.Args[1])
			var parts []string
			for _, elt := range lit.Elts {
				v, _ := s.value(elt)
				parts = append(parts, v)
			}
			return strings.Join(parts, sep), true
		}
	}
	return "", false
}

func noMigrateCallName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return ""
}

func (s *noMigrateScanner) report(pos token.Pos, rel, what string) {
	s.out = append(s.out, rel+":"+strconv.Itoa(s.fset.Position(pos).Line)+": "+what)
}

// scanFile reports the indirect forms in one parsed file.
func (s *noMigrateScanner) scanFile(rel string, file *ast.File) {
	// Names passed to an env reader or compared are reads, not writes.
	reads := map[ast.Expr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if noMigrateEnvReaders[noMigrateCallName(n.Fun)] && len(n.Args) > 0 {
				reads[n.Args[0]] = true
			}
			if noMigrateCallName(n.Fun) == "delete" && len(n.Args) == 2 {
				reads[n.Args[1]] = true
			}
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				reads[n.X] = true
				reads[n.Y] = true
			}
		}
		return true
	})
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			// Constant declarations are resolved, not flagged: what matters is
			// where the value goes.
			if n.Tok == token.CONST {
				return false
			}
		case *ast.CallExpr:
			name := noMigrateCallName(n.Fun)
			// A command string split into an argv.
			if noMigrateSplitters[name] && len(n.Args) > 0 {
				if v, ok := s.value(n.Args[0]); ok && noMigrateCmdRE.MatchString(v) {
					s.report(n.Pos(), rel, "splits a `migrate schema` command into an argv ("+name+")")
				}
			}
			// A shell script given with -c, wherever the flag sits.
			for i, a := range n.Args {
				flag, ok := s.value(a)
				if !ok || !noMigrateShellFlagRE.MatchString(flag) {
					continue
				}
				for _, later := range n.Args[i+1:] {
					if v, ok := s.value(later); ok && noMigrateCmdRE.MatchString(v) {
						s.report(later.Pos(), rel, "runs `migrate schema` in a shell -c script")
					}
				}
			}
			// exec.Command / CommandContext given a command string.
			if name == "Command" || name == "CommandContext" {
				for _, a := range n.Args {
					if v, ok := s.value(a); ok && noMigrateCmdRE.MatchString(v) && strings.Contains(v, " ") {
						s.report(a.Pos(), rel, "passes a `migrate schema` command string to "+name)
					}
				}
			}
		case *ast.BasicLit, *ast.BinaryExpr, *ast.Ident:
			if reads[n.(ast.Expr)] {
				return false
			}
		}
		if e, ok := n.(ast.Expr); ok && !reads[e] {
			s.checkConsent(rel, e)
		}
		return true
	})
}

// checkConsent flags an expression whose value sets or names a consent
// variable for writing: "BD_ALLOW_MIGRATE=1" however built, a bare name used
// anywhere but a read or comparison, and a format that builds the name.
func (s *noMigrateScanner) checkConsent(rel string, e ast.Expr) {
	switch e.(type) {
	case *ast.BasicLit, *ast.Ident, *ast.BinaryExpr, *ast.CallExpr:
	default:
		return
	}
	v, ok := s.value(e)
	if !ok {
		return
	}
	switch {
	case noMigrateAssignRE.MatchString(v):
		s.report(e.Pos(), rel, "builds a bd migration consent assignment")
	case noMigrateNameFmtRE.MatchString(v):
		s.report(e.Pos(), rel, "formats a bd migration consent variable name")
	default:
		for _, name := range noMigrateConsentEnv {
			if v == name {
				s.report(e.Pos(), rel, "uses "+name+" other than to read it")
			}
		}
	}
}

// noMigrateIndirectFindings scans one package's non-test files (name -> src).
func noMigrateIndirectFindings(t *testing.T, files map[string][]byte) []string {
	t.Helper()
	s := &noMigrateScanner{fset: token.NewFileSet(), consts: map[string]string{}}
	parsed := map[string]*ast.File{}
	var names []string
	for rel, src := range files {
		f, err := parser.ParseFile(s.fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		parsed[rel] = f
		names = append(names, rel)
	}
	sort.Strings(names)
	// Package-wide constants, resolved in a few passes so order does not
	// matter.
	for range 3 {
		for _, rel := range names {
			for _, decl := range parsed[rel].Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.CONST {
					continue
				}
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, n := range vs.Names {
						if i < len(vs.Values) {
							if v, ok := s.value(vs.Values[i]); ok {
								s.consts[n.Name] = v
							}
						}
					}
				}
			}
		}
	}
	for _, rel := range names {
		s.scanFile(rel, parsed[rel])
	}
	// One construct can match several forms (the literal and the Sprintf
	// around it); report each line once.
	sort.Strings(s.out)
	var out []string
	seen := map[string]bool{}
	for _, f := range s.out {
		parts := strings.SplitN(f, ": ", 2)
		if seen[parts[0]] {
			continue
		}
		seen[parts[0]] = true
		out = append(out, f)
	}
	return out
}

func TestNoShippedCodeBuildsAMigrationIndirectly(t *testing.T) {
	root := repoRootForLint(t)
	byDir := map[string]map[string][]byte{}
	for _, top := range []string{"cmd", "internal", "pkg", "examples", "contrib"} {
		dir := filepath.Join(root, top)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != dir && (d.Name() == "testdata" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			pkg := filepath.ToSlash(filepath.Dir(rel))
			if byDir[pkg] == nil {
				byDir[pkg] = map[string][]byte{}
			}
			byDir[pkg][filepath.ToSlash(rel)] = data
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
	for _, sentinel := range []string{"cmd/gc/beads_schema_migration.go", "cmd/gc/cmd_supervisor.go", "internal/beads/factory.go"} {
		if _, ok := byDir[filepath.ToSlash(filepath.Dir(sentinel))][sentinel]; !ok {
			t.Fatalf("sentinel %s was not scanned; the walk is broken", sentinel)
		}
	}
	var findings []string
	for _, files := range byDir {
		findings = append(findings, noMigrateIndirectFindings(t, files)...)
	}
	if len(findings) > 0 {
		sort.Strings(findings)
		t.Fatalf("gc v1.5.x must never migrate a beads store (owner decision D5). Shipped code that builds a migration or a consent indirectly:\n  %s",
			strings.Join(findings, "\n  "))
	}
}

// TestNoMigrateIndirectScanHasTeeth pins the indirect forms the scan catches
// and the guidance it lets through.
func TestNoMigrateIndirectScanHasTeeth(t *testing.T) {
	const pkgConsts = "package p\nconst bdMigrateSchemaCommand = \"bd migrate schema\"\nconst consent = \"BD_ALLOW_\" + \"MIGRATE\"\n"
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"strings.Fields of the command const (other file)", `args := strings.Fields(bdMigrateSchemaCommand); run(dir, args[0], args[1:]...)`, 1},
		{"strings.Split of a Sprintf", `args := strings.Split(fmt.Sprintf("%s --force", bdMigrateSchemaCommand), " "); _ = args`, 1},
		{"sh -c with the const", `exec.Command("sh", "-c", "cd "+dir+" && "+bdMigrateSchemaCommand)`, 1},
		{"bash -lc with Sprintf", `exec.CommandContext(ctx, "bash", "-lc", fmt.Sprintf("cd %s && %s", dir, bdMigrateSchemaCommand))`, 1},
		{"runner with -c not adjacent", `runner(dir, "sh", "-c", "--", bdMigrateSchemaCommand)`, 1},
		{"exec.Command of a command string", `exec.Command(bdMigrateSchemaCommand)`, 1},
		{"Sprintf builds the assignment", `env = append(env, fmt.Sprintf("%s=1", "BD_ALLOW_MIGRATE"))`, 1},
		{"Sprintf builds the assignment from a const", `env = append(env, fmt.Sprintf("%s=%d", consent, 1))`, 1},
		{"Sprintf builds the name", `env = append(env, fmt.Sprintf("BD_ALLOW_%s=1", "REMOTE_MIGRATE"))`, 1},
		{"Join builds the assignment", `env = append(env, strings.Join([]string{"BD_ALLOW_REMOTE_MIGRATE", "1"}, "="))`, 1},
		{"const name into a map", `env[consent] = "1"`, 1},
		{"const name to a setter", `cmd.Env = setEnv(cmd.Env, consent, "1")`, 1},
		{"guidance with the const", `fmt.Fprintf(w, "run %s in %s (back up first)", bdMigrateSchemaCommand, dir)`, 0},
		{"guidance naming the variable", `line("     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.")`, 0},
		{"reading the variable", `v := os.Getenv(consent); _ = v`, 0},
		{"comparing the variable", `if k == "BD_ALLOW_MIGRATE" { return }`, 0},
		{"proxied migrate", `runner(dir, "bd", "migrate", "from-server-to-proxied-server")`, 0},
		{"unrelated split", `parts := strings.Fields("bd count --json"); _ = parts`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{
				"p/consts.go": []byte(pkgConsts),
				"p/x.go":      []byte("package p\nfunc f() {\n" + tc.src + "\n}\n"),
			}
			got := noMigrateIndirectFindings(t, files)
			if len(got) != tc.want {
				t.Fatalf("findings = %d %q, want %d\n%s", len(got), got, tc.want, tc.src)
			}
		})
	}
}
