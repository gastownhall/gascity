package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

type implicitBuiltinPromptFixture struct {
	params *agentBuildParams
	agent  *config.Agent
	fs     *fsys.Fake
	path   string
	stderr *strings.Builder
}

func newImplicitBuiltinPromptFixture(t *testing.T, graph bool) implicitBuiltinPromptFixture {
	t.Helper()
	cityDir := writePrimeCity(t, implicitProviderCityTOML, map[string]string{})
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// The selector reads pack.toml through config. Keep that tiny manifest
	// owned, and inject prompt bytes through the existing filesystem seam.
	coreDir := filepath.Join(cityDir, "owned-core")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "pack.toml"), []byte("[pack]\nname = \"core\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.PackDirs = []string{coreDir}
	cfg.Daemon.FormulaV2 = nil // graph-worker is the default
	filename := "graph-worker.md"
	if !graph {
		disabled := false
		cfg.Daemon.FormulaV2 = &disabled
		filename = "pool-worker.template.md"
	}
	agent := findAgentByTemplate(cfg, "claude")
	if agent == nil || !agent.Implicit || agent.PromptTemplate != "" {
		t.Fatalf("fixture did not resolve a genuine implicit provider agent: %+v", agent)
	}
	selected := filepath.Join(coreDir, "assets", "prompts", filename)
	if got := startupPromptTemplate(cfg, agent); got != selected || got == "" {
		t.Fatalf("fixture selected %q, want nonempty builtin %q", got, selected)
	}
	fake := fsys.NewFake()
	fake.Dirs[cityDir] = true
	var stderr strings.Builder
	params := baseAgentBuildParams("implicit-city", cityDir, cfg, runtime.NewFake(), testBeaconTime, nil, &stderr)
	params.fs = fake
	params.lookPath = func(name string) (string, error) { return filepath.Join(cityDir, name), nil }
	return implicitBuiltinPromptFixture{params: params, agent: agent, fs: fake, path: selected, stderr: &stderr}
}

func (f implicitBuiltinPromptFixture) assertBuiltinRead(t *testing.T) {
	t.Helper()
	if f.agent.PromptTemplate != "" {
		t.Error("resolution replaced the empty configured prompt with an explicit path")
	}
	for _, call := range f.fs.Calls {
		readsBytes := call.Method == "ReadFile" || call.Method == "ReadRegularFile" || call.Method == "Open"
		if readsBytes && filepath.Clean(call.Path) == f.path {
			return
		}
	}
	t.Fatalf("resolveTemplate never read selected builtin %q", f.path)
}

func implicitPromptNamesPath(text, path string) bool {
	// A %q diagnostic escapes Windows separators; both forms identify the
	// selected path, without requiring one error-formatter spelling.
	return strings.Contains(text, path) || strings.Contains(text, strconv.Quote(path))
}

func TestResolveTemplateImplicitBuiltinPromptPoolRenders(t *testing.T) {
	f := newImplicitBuiltinPromptFixture(t, false)
	f.fs.Files[f.path] = []byte("IMPLICIT-POOL {{.AgentName}}\n")
	tp, err := resolveTemplate(f.params, f.agent, f.agent.QualifiedName(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "IMPLICIT-POOL " + f.agent.QualifiedName() + "\n"
	if !strings.HasPrefix(tp.Prompt, "[implicit-city] ") || !strings.Contains(tp.Prompt, want) || strings.Contains(tp.Prompt, "{{.AgentName}}") {
		t.Errorf("implicit pool prompt must render beneath its beacon: %q", tp.Prompt)
	}
	f.assertBuiltinRead(t)
}

func assertImplicitBuiltinRenderFailure(t *testing.T, body, cause string) {
	t.Helper()
	f := newImplicitBuiltinPromptFixture(t, false)
	f.fs.Files[f.path] = []byte(body)
	tp, err := resolveTemplate(f.params, f.agent, f.agent.QualifiedName(), nil)
	if err == nil {
		t.Fatalf("invalid implicit builtin %q resolved without error; startup prompt=%q", f.path, tp.Prompt)
	}
	if !strings.Contains(err.Error(), "rendering prompt_template") || !implicitPromptNamesPath(err.Error(), f.path) || !strings.Contains(err.Error(), cause) {
		t.Errorf("render failure must identify selected builtin and cause: %v", err)
	}
	if tp.Prompt != "" {
		t.Errorf("render failure returned a usable startup prompt: %q", tp.Prompt)
	}
	f.assertBuiltinRead(t)
}

func TestResolveTemplateImplicitBuiltinPromptPoolParseFailure(t *testing.T) {
	assertImplicitBuiltinRenderFailure(t, "IMPLICIT-POOL {{ .Unclosed", "unclosed action")
}

func TestResolveTemplateImplicitBuiltinPromptPoolExecutionFailure(t *testing.T) {
	assertImplicitBuiltinRenderFailure(t, `IMPLICIT-POOL {{template "unregistered-implicit-fragment" .}}`, `template "unregistered-implicit-fragment" not defined`)
}

func TestResolveTemplateImplicitBuiltinPromptGraphStaysLiteral(t *testing.T) {
	f := newImplicitBuiltinPromptFixture(t, true)
	const body = "IMPLICIT-GRAPH {{.AgentName}} {{template \"unregistered-implicit-fragment\" .}} {{ unclosed\n"
	f.fs.Files[f.path] = []byte(body)
	tp, err := resolveTemplate(f.params, f.agent, f.agent.QualifiedName(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tp.Prompt, "[implicit-city] ") || !strings.Contains(tp.Prompt, body) {
		t.Errorf("plain graph-worker.md must remain verbatim below the beacon: %q", tp.Prompt)
	}
	f.assertBuiltinRead(t)
}

func assertImplicitBuiltinReadFallback(t *testing.T, graph bool) {
	t.Helper()
	for _, name := range []string{"missing", "read-error"} {
		t.Run(name, func(t *testing.T) {
			f := newImplicitBuiltinPromptFixture(t, graph)
			cause := os.ErrNotExist.Error()
			if name == "read-error" {
				injected := errors.New("injected builtin prompt read unavailable")
				cause = injected.Error()
				f.fs.Files[f.path] = []byte("UNREADABLE-BUILTIN-BODY")
				f.fs.Errors[f.path] = &os.PathError{Op: "read", Path: f.path, Err: injected}
			}
			tp, err := resolveTemplate(f.params, f.agent, f.agent.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("read failure must preserve beacon fallback: %v", err)
			}
			diagnostic := f.stderr.String()
			if !implicitPromptNamesPath(diagnostic, f.path) || !strings.Contains(diagnostic, cause) {
				t.Errorf("read warning must name selected builtin and cause: %q", diagnostic)
			}
			f.assertBuiltinRead(t)
			control := *f.agent
			control.Implicit = false // existing prompt-less explicit-agent shape
			want, err := resolveTemplate(f.params, &control, control.QualifiedName(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if tp.Prompt != want.Prompt || !strings.HasPrefix(tp.Prompt, "[implicit-city] ") || strings.Contains(tp.Prompt, "UNREADABLE-BUILTIN-BODY") {
				t.Errorf("read failure changed beacon fallback: got%q, want%q", tp.Prompt, want.Prompt)
			}
		})
	}
}

func TestResolveTemplateImplicitBuiltinPromptPoolReadFallback(t *testing.T) {
	assertImplicitBuiltinReadFallback(t, false)
}

func TestResolveTemplateImplicitBuiltinPromptGraphReadFallback(t *testing.T) {
	assertImplicitBuiltinReadFallback(t, true)
}
