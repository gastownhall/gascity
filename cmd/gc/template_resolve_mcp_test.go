package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

func TestResolveTemplateMCPIntegration(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMCPSource(t, filepath.Join(cityPath, "mcp", "notes.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]
`)

	cityCfg := &config.City{
		Workspace:  config.Workspace{Provider: "gemini"},
		Providers:  map[string]config.ProviderSpec{"gemini": {Command: "echo", PromptMode: "none"}, "cursor": {Command: "echo", PromptMode: "none"}, "copilot": {Command: "echo", PromptMode: "none"}, "antigravity": {Command: "echo", PromptMode: "none"}},
		PackMCPDir: filepath.Join(cityPath, "mcp"),
	}

	buildParams := func(sessionProvider string) *agentBuildParams {
		return &agentBuildParams{
			city:            cityCfg,
			cityName:        "city",
			cityPath:        cityPath,
			workspace:       &cityCfg.Workspace,
			providers:       cityCfg.Providers,
			lookPath:        stubLookPath,
			fs:              fsys.OSFS{},
			rigs:            nil,
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			sessionProvider: sessionProvider,
		}
	}

	t.Run("scope root uses stage1 hash only", func(t *testing.T) {
		agent := &config.Agent{Name: "mayor", Scope: "city", Provider: "gemini"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if tp.FPExtra["mcp:gemini"] == "" {
			t.Fatalf("expected mcp fingerprint entry, got %+v", tp.FPExtra)
		}
		for _, entry := range tp.Hints.PreStart {
			if strings.Contains(entry, "internal project-mcp") {
				t.Fatalf("unexpected stage-2 project-mcp PreStart for scope-root workdir: %v", tp.Hints.PreStart)
			}
		}
	})

	t.Run("non scope root injects project-mcp prestart", func(t *testing.T) {
		agent := &config.Agent{
			Name:     "worker",
			Scope:    "city",
			Provider: "gemini",
			WorkDir:  ".gc/worktrees/worker-1",
		}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if tp.FPExtra["mcp:gemini"] == "" {
			t.Fatalf("expected mcp fingerprint entry, got %+v", tp.FPExtra)
		}
		found := false
		for _, entry := range tp.Hints.PreStart {
			if strings.Contains(entry, "internal project-mcp") {
				found = true
				if !strings.Contains(entry, "--agent worker") || !strings.Contains(entry, "--identity worker") {
					t.Fatalf("project-mcp PreStart missing identity/template flags: %q", entry)
				}
			}
		}
		if !found {
			t.Fatalf("expected stage-2 project-mcp PreStart, got %v", tp.Hints.PreStart)
		}
	})

	t.Run("non acp runtime excludes mcp servers", func(t *testing.T) {
		agent := &config.Agent{Name: "mayor", Scope: "city", Provider: "gemini"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if len(tp.MCPServers) != 0 {
			t.Fatalf("TemplateParams.MCPServers len = %d, want 0", len(tp.MCPServers))
		}
		cfg := templateParamsToConfig(tp)
		if len(cfg.MCPServers) != 0 {
			t.Fatalf("runtime.Config.MCPServers len = %d, want 0", len(cfg.MCPServers))
		}
	})

	t.Run("undeliverable runtime hard errors", func(t *testing.T) {
		agent := &config.Agent{
			Name:     "worker",
			Scope:    "city",
			Provider: "gemini",
			WorkDir:  ".gc/worktrees/worker-1",
		}
		_, err := resolveTemplate(buildParams("subprocess"), agent, agent.QualifiedName(), nil)
		if err == nil {
			t.Fatal("expected undeliverable MCP error, got nil")
		}
		if !strings.Contains(err.Error(), "effective MCP cannot be delivered") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unsupported provider starts without shared MCP", func(t *testing.T) {
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "copilot"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		for key := range tp.FPExtra {
			if strings.HasPrefix(key, "mcp:") {
				t.Fatalf("unexpected MCP fingerprint entry %q for an agent that receives no MCP", key)
			}
		}
	})

	t.Run("unsupported provider hard errors on its own MCP", func(t *testing.T) {
		agentMCP := filepath.Join(cityPath, "agents", "worker", "mcp")
		writeMCPSource(t, filepath.Join(agentMCP, "private.toml"), `
name = "private"
command = "uvx"
`)
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "copilot", MCPDir: agentMCP}
		_, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err == nil {
			t.Fatal("expected unsupported provider error, got nil")
		}
		if !strings.Contains(err.Error(), `runs on the "copilot" harness, which cannot receive MCP`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("cursor provider starts without a shared http server", func(t *testing.T) {
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "cursor"}
		stdioOnly, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		search := filepath.Join(cityPath, "mcp", "search.toml")
		writeMCPSource(t, search, `
name = "search"
url = "https://mcp.example.test/search"
`)
		defer os.Remove(search) //nolint:errcheck // test cleanup
		withHTTP, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate with a shared http server: %v", err)
		}
		if got := withHTTP.FPExtra["mcp:cursor"]; got == "" || got != stdioOnly.FPExtra["mcp:cursor"] {
			t.Fatalf("cursor fingerprint = %q, want the stdio-only projection %q", got, stdioOnly.FPExtra["mcp:cursor"])
		}
	})

	t.Run("cursor provider hard errors on its own http server", func(t *testing.T) {
		agentMCP := filepath.Join(cityPath, "agents", "editor", "mcp")
		writeMCPSource(t, filepath.Join(agentMCP, "private.toml"), `
name = "private"
url = "https://mcp.example.test/private"
`)
		agent := &config.Agent{Name: "editor", Scope: "city", Provider: "cursor", MCPDir: agentMCP}
		_, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err == nil {
			t.Fatal("expected unsupported transport error, got nil")
		}
		if !strings.Contains(err.Error(), `gc projects only stdio MCP servers for the "cursor" harness`) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("cursor provider accepts mcp", func(t *testing.T) {
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "cursor"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if tp.FPExtra["mcp:cursor"] == "" {
			t.Fatalf("expected cursor mcp fingerprint entry, got %+v", tp.FPExtra)
		}
	})

	t.Run("antigravity provider accepts mcp", func(t *testing.T) {
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "antigravity"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if tp.FPExtra["mcp:antigravity"] == "" {
			t.Fatalf("expected antigravity mcp fingerprint entry, got %+v", tp.FPExtra)
		}
	})

	t.Run("control dispatcher skips inherited pack mcp", func(t *testing.T) {
		cfg := &config.City{
			Workspace:  config.Workspace{Provider: "claude"},
			Providers:  map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none"}},
			Daemon:     config.DaemonConfig{FormulaV2: boolPtr(true)},
			PackMCPDir: filepath.Join(cityPath, "mcp"),
		}
		control := &config.Agent{
			Name:         config.ControlDispatcherAgentName,
			StartCommand: config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames: []string{"gc"},
		}
		params := &agentBuildParams{
			city:            cfg,
			cityName:        "city",
			cityPath:        cityPath,
			workspace:       &cfg.Workspace,
			providers:       cfg.Providers,
			lookPath:        stubLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			sessionProvider: "tmux",
		}

		tp, err := resolveTemplate(params, control, control.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate(control-dispatcher): %v", err)
		}
		if len(tp.MCPServers) != 0 {
			t.Fatalf("control-dispatcher MCPServers len = %d, want 0", len(tp.MCPServers))
		}
		if got := tp.FPExtra["mcp:claude"]; got != "" {
			t.Fatalf("control-dispatcher unexpectedly contributed MCP fingerprint %q", got)
		}
	})

	t.Run("wrapped opencode provider accepts mcp", func(t *testing.T) {
		cityCfg.Providers["wrapped-opencode"] = config.ProviderSpec{
			Base:       stringPtr("builtin:opencode"),
			Command:    "echo",
			PromptMode: "none",
		}
		agent := &config.Agent{Name: "worker", Scope: "city", Provider: "wrapped-opencode"}
		tp, err := resolveTemplate(buildParams("tmux"), agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if tp.FPExtra["mcp:opencode"] == "" {
			t.Fatalf("expected opencode mcp fingerprint entry, got %+v", tp.FPExtra)
		}
	})

	t.Run("nil city hard-errors when MCP would resolve non-empty", func(t *testing.T) {
		// Regression guard: the prior fallback silently constructed a
		// synthetic City that omitted imports/implicit/bootstrap layers,
		// so tests saw a different MCP precedence stack than production.
		// resolveTemplate now refuses to proceed when the synthetic
		// fallback would yield non-empty MCP — tests exercising MCP
		// must construct a real config.City.
		params := buildParams("tmux")
		params.city = nil
		params.packDirs = []string{cityPath}
		agent := &config.Agent{Name: "mayor", Scope: "city", Provider: "gemini"}
		_, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
		if err == nil {
			t.Fatal("expected hard error when synthetic fallback would resolve MCP, got nil")
		}
		if !strings.Contains(err.Error(), "resolveTemplate invoked without config.City") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// TestResolveTemplateMCPExecPackRuntimeKeyedOnCapability is the permanent
// regression test for gastownhall/gascity#9006 item (3a): an exec-backed
// runtime (a pack's [runtimes.<name>] or an exec:<script> selection) with MCP
// configured resolves wherever its runtime reports the host capability the
// delivery stage needs, and hard-errors only where it does not. No runtime
// name is involved in admission.
func TestResolveTemplateMCPExecPackRuntimeKeyedOnCapability(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeMCPSource(t, filepath.Join(cityPath, "mcp", "notes.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]
`)
	const packRuntime = "pack-rt"
	cityCfg := &config.City{
		Workspace:  config.Workspace{Provider: "gemini"},
		Providers:  map[string]config.ProviderSpec{"gemini": {Command: "echo", PromptMode: "none"}},
		PackMCPDir: filepath.Join(cityPath, "mcp"),
		Runtimes: map[string]config.DiscoveredRuntime{
			packRuntime: {Name: packRuntime, Command: "/packs/rt/bin/gc-runtime"},
		},
	}
	buildParams := func(sessionProvider string) *agentBuildParams {
		return &agentBuildParams{
			city:            cityCfg,
			cityName:        "city",
			cityPath:        cityPath,
			workspace:       &cityCfg.Workspace,
			providers:       cityCfg.Providers,
			lookPath:        stubLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			sessionProvider: sessionProvider,
		}
	}
	scopeRootAgent := func() *config.Agent {
		return &config.Agent{Name: "worker", Scope: "city", Provider: "gemini"}
	}
	worktreeAgent := func() *config.Agent {
		return &config.Agent{Name: "worker", Scope: "city", Provider: "gemini", WorkDir: ".gc/worktrees/worker-1"}
	}
	hasProjectMCPPreStart := func(tp TemplateParams) bool {
		for _, entry := range tp.Hints.PreStart {
			if strings.Contains(entry, "internal project-mcp") {
				return true
			}
		}
		return false
	}

	for _, selection := range []string{packRuntime, "exec:/opt/bin/gc-session"} {
		selection := selection
		t.Run(selection+" with host filesystem and host PreStart resolves", func(t *testing.T) {
			stubExecRuntimeHostCapabilities(t, func(_, _, _ string) runtime.HostCapabilities {
				return runtime.HostCapabilities{SharesHostFilesystem: true, RunsHostPreStart: true}
			})
			agent := scopeRootAgent()
			tp, err := resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("stage-1 resolveTemplate: %v", err)
			}
			if tp.FPExtra["mcp:gemini"] == "" || hasProjectMCPPreStart(tp) {
				t.Fatalf("stage-1 delivery: FPExtra=%+v PreStart=%v, want an MCP hash and no project-mcp PreStart", tp.FPExtra, tp.Hints.PreStart)
			}
			agent = worktreeAgent()
			tp, err = resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("stage-2 resolveTemplate: %v", err)
			}
			if tp.FPExtra["mcp:gemini"] == "" || !hasProjectMCPPreStart(tp) {
				t.Fatalf("stage-2 delivery: FPExtra=%+v PreStart=%v, want an MCP hash and a project-mcp PreStart", tp.FPExtra, tp.Hints.PreStart)
			}
		})

		t.Run(selection+" with host filesystem only delivers at the scope root", func(t *testing.T) {
			stubExecRuntimeHostCapabilities(t, func(_, _, _ string) runtime.HostCapabilities {
				return runtime.HostCapabilities{SharesHostFilesystem: true}
			})
			agent := scopeRootAgent()
			if _, err := resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil); err != nil {
				t.Fatalf("stage-1 resolveTemplate: %v", err)
			}
			agent = worktreeAgent()
			_, err := resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil)
			if err == nil || !strings.Contains(err.Error(), "effective MCP cannot be delivered") {
				t.Fatalf("stage-2 without host PreStart: err = %v, want the undeliverable-MCP error", err)
			}
		})

		// A runtime that reports no host capability (here, a script whose
		// handshake cannot be read) keeps the hard error — the honest
		// answer, not a silent drop.
		t.Run(selection+" without host capabilities hard errors", func(t *testing.T) {
			agent := scopeRootAgent()
			_, err := resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil)
			if err == nil || !strings.Contains(err.Error(), "effective MCP cannot be delivered") {
				t.Fatalf("err = %v, want the undeliverable-MCP error", err)
			}
		})
	}

	// The real path (#9006 item 3b): no stand-in. A script whose own
	// handshake declares locality=local with fs.host resolves at the scope
	// root and in a worktree, for a pack runtime and an exec: selection
	// alike; one declaring fs.host without locality=local, or locality=local
	// alone (a container on the host), still errors.
	scripts := t.TempDir()
	writeHandshakeScript := func(name, handshake string) string {
		path := filepath.Join(scripts, name)
		body := "#!/bin/sh\nif [ \"$1\" = protocol ]; then echo '" + handshake + "'; exit 0; fi\nexit 2\n"
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tc := range []struct {
		name, handshake string
		resolves        bool
	}{
		{"local with fs.host", `{"version":0,"capabilities":["fs.host"],"locality":"local"}`, true},
		{"fs.host without locality", `{"version":0,"capabilities":["fs.host"]}`, false},
		{"local without fs.host", `{"version":0,"capabilities":[],"locality":"local"}`, false},
	} {
		script := writeHandshakeScript(strings.ReplaceAll(tc.name, " ", "-"), tc.handshake)
		cityCfg.Runtimes[packRuntime] = config.DiscoveredRuntime{Name: packRuntime, Command: script}
		for _, selection := range []string{packRuntime, "exec:" + script} {
			for _, agent := range []*config.Agent{scopeRootAgent(), worktreeAgent()} {
				tp, err := resolveTemplate(buildParams(selection), agent, agent.QualifiedName(), nil)
				where := "scope root"
				if agent.WorkDir != "" {
					where = "worktree"
				}
				switch {
				case tc.resolves && err != nil:
					t.Errorf("%s, %s at the %s: resolveTemplate = %v, want it to resolve", tc.name, selection, where, err)
				case tc.resolves && tp.FPExtra["mcp:gemini"] == "":
					t.Errorf("%s, %s at the %s: no MCP delivered (FPExtra=%+v)", tc.name, selection, where, tp.FPExtra)
				case tc.resolves && where == "worktree" && !hasProjectMCPPreStart(tp):
					t.Errorf("%s, %s in a worktree: no project-mcp PreStart (PreStart=%v)", tc.name, selection, tp.Hints.PreStart)
				case !tc.resolves && (err == nil || !strings.Contains(err.Error(), "effective MCP cannot be delivered")):
					t.Errorf("%s, %s at the %s: err = %v, want the undeliverable-MCP error", tc.name, selection, where, err)
				}
			}
		}
	}
}
