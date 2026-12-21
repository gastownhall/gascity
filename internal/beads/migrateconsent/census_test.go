// Package migrateconsent holds the site-granular census behind gc's migration
// invariant (PHASE3 P3-03, FP-11, OD-P3-1): gc never migrates a user's store.
//
// Two things could make gc migrate a beads database, and the census pins both
// to the sites that are policy:
//
//   - `bd migrate schema`. gc runs it in exactly one place,
//     finish_bd_schema_migrations in the bd pack's gc-beads-bd.sh, and only
//     behind init_bootstraps_database: a database this init created, or an
//     interrupted, issue-free bootstrap it just reset. That is consent by
//     creation, the rule beads applies to itself (#9273). No other shell or Go
//     code gc ships runs a bd `migrate` verb with `schema`.
//   - bd's migrate-consent variables. BD_ALLOW_REMOTE_MIGRATE and
//     BD_ALLOW_MIGRATE are consent to a one-way migration, read by bd and by
//     the linked beads library from the process environment. gc names them
//     only where it projects the city's beads.allow_schema_behind_migrate
//     opt-in (BD_ALLOW_REMOTE_MIGRATE alone) and where it withholds or scrubs
//     them. It never sets BD_ALLOW_MIGRATE.
//
// A new site is a deliberate policy change: add one line to the matching list
// below and say why. A list entry that no longer matches anything fails too, so
// the lists stay a true statement of where the variables are named.
package migrateconsent

import (
	"fmt"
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

	"github.com/gastownhall/gascity/internal/bazeltest"
)

const (
	allowMigrate       = "BD_ALLOW_MIGRATE"
	allowRemoteMigrate = "BD_ALLOW_REMOTE_MIGRATE"
)

// consentConstants are the Go identifiers that name a consent variable, so a
// use through the constant counts as a site just like the literal.
var consentConstants = map[string]string{
	"BDAllowRemoteMigrateEnvKey": allowRemoteMigrate,
	"BDAllowMigrateEnvKey":       allowMigrate,
}

// consentSites lists, per variable, every place outside tests that names it,
// as "<repo path>#<enclosing declaration or shell function>". Shell top-level
// code is "#<top>".
var consentSites = map[string][]string{
	allowRemoteMigrate: {
		// The constant itself.
		"internal/beads/native_dolt_store.go#BDAllowRemoteMigrateEnvKey",
		// The direct native open's projection list: unset unless the
		// caller's env carries it.
		"internal/beads/native_dolt_store.go#bdRemoteMigrateOpenEnvKeys",
		// The proxied window's scrub list.
		"internal/beads/native_dolt_proxied_open.go#proxiedOnlyOpenEnvKeys",
		// The opt-in projection (beads.allow_schema_behind_migrate) and its
		// delete without the opt-in, shared by the native and observation open envs.
		"cmd/gc/bd_env.go#applyNativeOpenSchemaDecision",
		// The bd child scrub list: every bd child env builder removes it,
		// inherited or overridden (PHASE3 P3-03b).
		"internal/beads/bd_migrate_consent_env.go#BDMigrateConsentEnvKeys",
		// The bd pack script unsets it at entry, whatever environment
		// reaches the script (PHASE3 P3-03b).
		"examples/bd/assets/scripts/gc-beads-bd.sh#<top>",
	},
	allowMigrate: {
		// The constant itself.
		"internal/beads/native_dolt_store.go#BDAllowMigrateEnvKey",
		// The direct native open's withhold list, projected from no env, so
		// every open window unsets it whatever the caller's env carries.
		"internal/beads/native_dolt_store.go#bdAllowMigrateOpenEnvKeys",
		// The proxied window's scrub list.
		"internal/beads/native_dolt_proxied_open.go#proxiedOnlyOpenEnvKeys",
		// The native open env drops it, with or without the opt-in.
		"cmd/gc/bd_env.go#applyNativeOpenSchemaDecision",
		// The bd child scrub list: every bd child env builder removes it,
		// inherited or overridden (PHASE3 P3-03b).
		"internal/beads/bd_migrate_consent_env.go#BDMigrateConsentEnvKeys",
		// The bd pack script unsets it at entry, whatever environment
		// reaches the script (PHASE3 P3-03b).
		"examples/bd/assets/scripts/gc-beads-bd.sh#<top>",
	},
}

// testOnlySites are non-test files that name a consent variable for a test
// fixture only (design §3.2 item 5): LegacyInitEnv builds the legacy-shape
// fixtures on a throwaway server, where the consent is what they exercise.
var testOnlySites = []string{
	"test/acceptance/helpers/beads_topology.go#LegacyInitEnv",
}

// testOnlyMigrateSites are non-test Go files that run `bd migrate schema` for
// a test fixture only: the acceptance harness's schema probe migrates a
// throwaway SQLite database under its own temp directory to learn which schema
// the pinned bd writes.
var testOnlyMigrateSites = []string{
	"test/acceptance/helpers/bd_schema_parity.go#bdSchemaProbeCommand",
}

// The one `bd migrate schema` gc runs.
const (
	bootstrapMigrateScript   = "examples/bd/assets/scripts/gc-beads-bd.sh"
	bootstrapMigrateFunction = "finish_bd_schema_migrations"
)

// bootstrapGuard is the guard that must precede the invocation inside
// finish_bd_schema_migrations: leave every database this init is not
// bootstrapping at the schema it has.
var bootstrapGuard = regexp.MustCompile(`(?m)^\s*if ! init_bootstraps_database; then\n(?:[^\n]*\n)*?\s*return 0\n\s*fi\n`)

// TestGCNamesMigrateConsentOnlyAtPolicySites is the environment half of the
// census, over every non-test Go file and every shell script.
func TestGCNamesMigrateConsentOnlyAtPolicySites(t *testing.T) {
	root := bazeltest.RepoRoot(t)
	found := map[string]map[string]bool{allowMigrate: {}, allowRemoteMigrate: {}}
	goFiles, shellFiles := 0, 0
	walkSources(t, root, func(rel string, src []byte) {
		switch {
		case strings.HasSuffix(rel, ".go"):
			goFiles++
			for _, s := range goConsentSites(t, rel, src) {
				found[s.variable][s.site] = true
			}
		case isShell(rel):
			shellFiles++
			for _, s := range shellConsentSites(rel, src) {
				found[s.variable][s.site] = true
			}
		}
	})
	if goFiles < 100 || shellFiles < 5 {
		t.Fatalf("scanned %d Go and %d shell files under %s; the census needs the declared source tree (//:repo_source_tree) in the test's data", goFiles, shellFiles, root)
	}
	allowedTestOnly := map[string]bool{}
	for _, s := range testOnlySites {
		allowedTestOnly[s] = true
	}
	for _, variable := range []string{allowMigrate, allowRemoteMigrate} {
		allowed := map[string]bool{}
		for _, s := range consentSites[variable] {
			allowed[s] = true
			if !found[variable][s] {
				t.Errorf("%s: listed site %s no longer names it; drop the line, or restore the projection/scrub it stood for", variable, s)
			}
		}
		for _, s := range sortedKeys(found[variable]) {
			if !allowed[s] && !allowedTestOnly[s] {
				t.Errorf("%s is named at %s, which is not a policy site: gc never sets bd's migrate consent and never lets an ambient one reach the linked library (PHASE3 P3-03, OD-P3-1). A new projection or scrub site is one added line in consentSites, with a reason.", variable, s)
			}
		}
	}
}

// TestGCRunsMigrateSchemaOnlyOnADatabaseItBootstraps is the verb half: the
// shipped shell has exactly one bd `migrate` invocation, `migrate schema` in
// finish_bd_schema_migrations behind init_bootstraps_database, and no Go code
// builds a `migrate schema` argument list.
func TestGCRunsMigrateSchemaOnlyOnADatabaseItBootstraps(t *testing.T) {
	root := bazeltest.RepoRoot(t)
	var sites []migrateSite
	var goSites []string
	walkSources(t, root, func(rel string, src []byte) {
		switch {
		case strings.HasSuffix(rel, ".go"):
			goSites = append(goSites, goMigrateSchemaSites(t, rel, src)...)
		case isShell(rel):
			sites = append(sites, shellMigrateSites(rel, src)...)
		}
	})
	testOnly := map[string]bool{}
	for _, s := range testOnlyMigrateSites {
		testOnly[s] = true
	}
	for _, s := range goSites {
		if testOnly[s] {
			continue
		}
		t.Errorf("Go code builds a bd `migrate schema` argument list at %s; gc runs `bd migrate schema` only from %s's %s", s, bootstrapMigrateScript, bootstrapMigrateFunction)
	}
	if len(sites) != 1 {
		var where []string
		for _, s := range sites {
			where = append(where, s.String())
		}
		t.Fatalf("found %d bd `migrate` invocations in shipped shell, want exactly 1 (%s's %s): %v", len(sites), bootstrapMigrateScript, bootstrapMigrateFunction, where)
	}
	if err := sites[0].isBootstrapMigrate(); err != nil {
		t.Fatal(err)
	}
}

// TestCensusScannersCatchANewSite proves the scanners see the shapes a
// regression would take, so a green census means something.
func TestCensusScannersCatchANewSite(t *testing.T) {
	t.Run("go literal, constant use and exec args", func(t *testing.T) {
		src := []byte(`package x

import "os"

const comment = "prose that mentions BD_ALLOW_MIGRATE is not a site"

// BD_ALLOW_MIGRATE in a comment is not a site either.
func leak(env map[string]string) {
	env["BD_ALLOW_MIGRATE"] = "1"
	env[beads.BDAllowRemoteMigrateEnvKey] = "1"
	_ = os.Setenv("BD_ALLOW_REMOTE_MIGRATE=1", "")
	run("bd", "migrate", "schema")
}
`)
		got := map[string]bool{}
		for _, s := range goConsentSites(t, "x/x.go", src) {
			got[s.variable+" "+s.site] = true
		}
		for _, want := range []string{
			allowMigrate + " x/x.go#leak",
			allowRemoteMigrate + " x/x.go#leak",
		} {
			if !got[want] {
				t.Errorf("goConsentSites missed %q; got %v", want, got)
			}
		}
		if len(got) != 2 {
			t.Errorf("goConsentSites = %v, want only the two sites in leak", got)
		}
		if sites := goMigrateSchemaSites(t, "x/x.go", src); len(sites) != 1 || sites[0] != "x/x.go#leak" {
			t.Errorf("goMigrateSchemaSites = %v, want [x/x.go#leak]", sites)
		}
	})
	t.Run("shell", func(t *testing.T) {
		src := []byte(`#!/bin/sh
# bd migrate schema in a comment is not a site
export BD_ALLOW_MIGRATE=1
heal() {
    echo "run 'bd migrate schema' yourself"
    bd migrate schema
}
`)
		consent := shellConsentSites("x.sh", src)
		if len(consent) != 1 || consent[0].site != "x.sh#<top>" || consent[0].variable != allowMigrate {
			t.Errorf("shellConsentSites = %+v, want one BD_ALLOW_MIGRATE site at x.sh#<top>", consent)
		}
		sites := shellMigrateSites("x.sh", src)
		if len(sites) != 1 || sites[0].function != "heal" {
			t.Fatalf("shellMigrateSites = %+v, want the one invocation in heal", sites)
		}
		if err := sites[0].isBootstrapMigrate(); err == nil {
			t.Error("an unguarded `bd migrate schema` in another function passed isBootstrapMigrate")
		}
	})
	t.Run("an unguarded bootstrap migrate", func(t *testing.T) {
		src := []byte(`finish_bd_schema_migrations() {
    local dir="$1"
    run_bd_pinned "$dir" migrate schema --quiet
}
`)
		sites := shellMigrateSites(bootstrapMigrateScript, src)
		if len(sites) != 1 {
			t.Fatalf("shellMigrateSites = %+v, want one", sites)
		}
		if err := sites[0].isBootstrapMigrate(); err == nil || !strings.Contains(err.Error(), "init_bootstraps_database") {
			t.Errorf("isBootstrapMigrate = %v, want the missing init_bootstraps_database guard named", err)
		}
	})
}

type consentSite struct{ variable, site string }

// goConsentSites reports each declaration of a Go file that names a consent
// variable: a string literal that is the variable's name or assigns it
// ("NAME=..."), or a use of a constant that holds it. Comments and prose
// that merely mention a name are not sites.
func goConsentSites(t *testing.T, rel string, src []byte) []consentSite {
	t.Helper()
	if !bytesContainAny(src, allowMigrate, allowRemoteMigrate, "BDAllowRemoteMigrateEnvKey", "BDAllowMigrateEnvKey") {
		return nil
	}
	file := parseGo(t, rel, src)
	var out []consentSite
	forEachDecl(file, func(name string, node ast.Node) {
		ast.Inspect(node, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.BasicLit:
				if v.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(v.Value)
				if err != nil {
					return true
				}
				for _, variable := range []string{allowMigrate, allowRemoteMigrate} {
					if s == variable || strings.HasPrefix(s, variable+"=") {
						out = append(out, consentSite{variable, rel + "#" + name})
					}
				}
			case *ast.Ident:
				if variable, ok := consentConstants[v.Name]; ok {
					out = append(out, consentSite{variable, rel + "#" + name})
				}
			}
			return true
		})
	})
	return out
}

// goMigrateSchemaSites reports each declaration that builds an argument list
// holding "migrate" immediately followed by "schema".
func goMigrateSchemaSites(t *testing.T, rel string, src []byte) []string {
	t.Helper()
	if !bytesContainAny(src, `"migrate"`) {
		return nil
	}
	file := parseGo(t, rel, src)
	var out []string
	forEachDecl(file, func(name string, node ast.Node) {
		ast.Inspect(node, func(n ast.Node) bool {
			var list []ast.Expr
			switch v := n.(type) {
			case *ast.CallExpr:
				list = v.Args
			case *ast.CompositeLit:
				list = v.Elts
			default:
				return true
			}
			for i := 0; i+1 < len(list); i++ {
				if stringLit(list[i]) == "migrate" && stringLit(list[i+1]) == "schema" {
					out = append(out, rel+"#"+name)
				}
			}
			return true
		})
	})
	return out
}

func stringLit(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return s
}

func parseGo(t *testing.T, rel string, src []byte) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	return file
}

// forEachDecl calls fn with each top-level declaration's name: a function
// (methods by their own name), or each spec of a const, var or type block.
func forEachDecl(file *ast.File, fn func(name string, node ast.Node)) {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			fn(d.Name.Name, d)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					fn(s.Names[0].Name, s)
				case *ast.TypeSpec:
					fn(s.Name.Name, s)
				}
			}
		}
	}
}

// shellLine is one line of shell code with quoted text and comments blanked.
type shellLine struct {
	number   int
	function string
	code     string
}

var (
	shellFuncStart = regexp.MustCompile(`^\s*(?:function\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(\)\s*\{?\s*$`)
	shellFuncEnd   = regexp.MustCompile(`^\}\s*$`)
	shellMigrate   = regexp.MustCompile(`(^|[^A-Za-z0-9_-])migrate([^A-Za-z0-9_-]|$)`)
	shellSchema    = regexp.MustCompile(`(^|[^A-Za-z0-9_-])migrate\s+schema([^A-Za-z0-9_-]|$)`)
)

// shellCode splits a script into lines of code, tracking the enclosing
// function (a top-level `name() {` ... `}` block) and blanking quoted text and
// comments, so an echo or a comment that mentions a command is not the
// command. Quote state resets at every line: a quote that spans lines (or an
// apostrophe in a heredoc) then exposes text as code, which can only add a
// site and fail the census loudly, never hide one.
func shellCode(src []byte) []shellLine {
	var out []shellLine
	function := "<top>"
	for i, raw := range strings.Split(string(src), "\n") {
		if m := shellFuncStart.FindStringSubmatch(raw); m != nil {
			function = m[1]
		} else if shellFuncEnd.MatchString(raw) {
			out = append(out, shellLine{number: i + 1, function: function})
			function = "<top>"
			continue
		}
		var quote byte
		var b strings.Builder
		for j := 0; j < len(raw); j++ {
			c := raw[j]
			if quote != 0 {
				if quote == '"' && c == '\\' {
					j++
					continue
				}
				if c == quote {
					quote = 0
					b.WriteByte(' ')
				}
				continue
			}
			switch {
			case c == '\'' || c == '"':
				quote = c
			case c == '\\':
				j++
				b.WriteByte(' ')
			case c == '#' && (j == 0 || strings.IndexByte(" \t;(|&", raw[j-1]) >= 0):
				j = len(raw)
			default:
				b.WriteByte(c)
			}
		}
		out = append(out, shellLine{number: i + 1, function: function, code: b.String()})
	}
	return out
}

func shellConsentSites(rel string, src []byte) []consentSite {
	if !bytesContainAny(src, allowMigrate, allowRemoteMigrate) {
		return nil
	}
	var out []consentSite
	// Quoted text counts here: `env "BD_ALLOW_MIGRATE=1"` sets it as surely
	// as an unquoted assignment. Only comments are skipped.
	for i, raw := range strings.Split(string(src), "\n") {
		code := stripShellComment(raw)
		for _, variable := range []string{allowMigrate, allowRemoteMigrate} {
			if shellWord(variable).MatchString(code) {
				out = append(out, consentSite{variable, rel + "#" + shellFunctionAt(src, i+1)})
			}
		}
	}
	return out
}

func shellWord(name string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^A-Za-z0-9_])` + name + `([^A-Za-z0-9_]|$)`)
}

func stripShellComment(line string) string {
	var quote byte
	for j := 0; j < len(line); j++ {
		c := line[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#' && (j == 0 || strings.IndexByte(" \t;(|&", line[j-1]) >= 0):
			return line[:j]
		}
	}
	return line
}

func shellFunctionAt(src []byte, number int) string {
	for _, l := range shellCode(src) {
		if l.number == number {
			return l.function
		}
	}
	return "<top>"
}

type migrateSite struct {
	rel      string
	function string
	number   int
	schema   bool
	body     string // the function's source up to the invocation line
}

func (s migrateSite) String() string {
	return fmt.Sprintf("%s:%d (%s)", s.rel, s.number, s.function)
}

// isBootstrapMigrate reports why s is not gc's one permitted migrate: `migrate
// schema` in finish_bd_schema_migrations of the bd pack's script, behind the
// init_bootstraps_database guard.
func (s migrateSite) isBootstrapMigrate() error {
	if s.rel != bootstrapMigrateScript || s.function != bootstrapMigrateFunction {
		return fmt.Errorf("bd `migrate` runs at %s; gc runs it only in %s's %s", s, bootstrapMigrateScript, bootstrapMigrateFunction)
	}
	if !s.schema {
		return fmt.Errorf("%s runs a bd `migrate` other than `migrate schema`", s)
	}
	if !bootstrapGuard.MatchString(s.body) {
		return fmt.Errorf("%s runs `bd migrate schema` without first returning when init_bootstraps_database fails: gc migrates only a database it is bootstrapping (#9273, OD-P3-1)", s)
	}
	return nil
}

// shellMigrateSites reports each line of shell code that names `migrate` as a
// word outside quotes and comments: a bd migrate verb.
func shellMigrateSites(rel string, src []byte) []migrateSite {
	if !bytesContainAny(src, "migrate") {
		return nil
	}
	lines := strings.Split(string(src), "\n")
	var out []migrateSite
	start := 0
	for _, l := range shellCode(src) {
		if l.code == "" && l.function == "<top>" {
			continue
		}
		if shellFuncStart.MatchString(lines[l.number-1]) {
			start = l.number - 1
		}
		if !shellMigrate.MatchString(l.code) {
			continue
		}
		body := ""
		if l.function != "<top>" {
			body = strings.Join(lines[start:l.number-1], "\n") + "\n"
		}
		out = append(out, migrateSite{rel: rel, function: l.function, number: l.number, schema: shellSchema.MatchString(l.code), body: body})
	}
	return out
}

func isShell(rel string) bool {
	return strings.HasSuffix(rel, ".sh") || strings.HasSuffix(rel, ".bash")
}

// walkSources calls fn with every non-test Go file and every shell script
// under root, by repo-relative slash path. Markdown, test files and testdata
// are not gc's shipped code.
func walkSources(t *testing.T, root string, fn func(rel string, src []byte)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" || name == "node_modules" || strings.HasPrefix(name, "bazel-")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, "_test.go") || (!strings.HasSuffix(name, ".go") && !isShell(name)) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), src)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func bytesContainAny(src []byte, needles ...string) bool {
	s := string(src)
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
