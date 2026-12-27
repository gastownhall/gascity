package materialize

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

func TestMCPIdentityForFilename(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		want     string
		wantOkay bool
	}{
		{name: "foo.toml", want: "foo", wantOkay: true},
		{name: "foo.template.toml", want: "foo", wantOkay: true},
		{name: "foo.md", wantOkay: false},
	}
	for _, tt := range tests {
		got, ok := MCPIdentityForFilename(tt.name)
		if ok != tt.wantOkay || got != tt.want {
			t.Fatalf("%q => (%q, %v), want (%q, %v)", tt.name, got, ok, tt.want, tt.wantOkay)
		}
	}
}

func TestLoadMCPDirParsesAndNormalizes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tool.template.toml"), []byte(`
name = "tool"
description = "desc"
command = "./scripts/run.sh"
args = ["--city", "{{.CityRoot}}"]
[env]
TOKEN = "{{.Token}}"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	servers, err := LoadMCPDir(dir, "city", map[string]string{
		"CityRoot": "/tmp/city",
		"Token":    "abc",
	})
	if err != nil {
		t.Fatalf("LoadMCPDir: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("len(servers)=%d, want 1", len(servers))
	}
	server := servers[0]
	if server.Transport != MCPTransportStdio {
		t.Fatalf("Transport=%q, want %q", server.Transport, MCPTransportStdio)
	}
	if server.Command != filepath.Join(dir, "scripts", "run.sh") {
		t.Fatalf("Command=%q, want %q", server.Command, filepath.Join(dir, "scripts", "run.sh"))
	}
	if server.Args[1] != "/tmp/city" {
		t.Fatalf("Args=%v, expected template expansion", server.Args)
	}
	if got := server.Env["TOKEN"]; got != "abc" {
		t.Fatalf("Env[TOKEN]=%q, want abc", got)
	}
}

func TestLoadMCPDirRejectsDuplicateLogicalNames(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "foo.toml"), `name = "foo"`+"\ncommand = \"uvx\"\n")
	mustWriteFile(t, filepath.Join(dir, "foo.template.toml"), `name = "foo"`+"\ncommand = \"uvx\"\n")

	_, err := LoadMCPDir(dir, "city", nil)
	if err == nil || !strings.Contains(err.Error(), `duplicate logical server "foo"`) {
		t.Fatalf("LoadMCPDir error=%v, want duplicate logical name", err)
	}
}

func TestLoadMCPDirWrapsReadDirErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := filepath.Join(dir, "not-a-dir")
	mustWriteFile(t, file, "x")

	_, err := LoadMCPDir(file, "city", nil)
	if err == nil || !strings.Contains(err.Error(), "reading mcp dir") {
		t.Fatalf("LoadMCPDir error=%v, want wrapped directory read error", err)
	}
}

func TestLoadMCPDirValidatesNameAndTransport(t *testing.T) {
	t.Parallel()

	tests := []struct {
		filename string
		body     string
		wantErr  string
	}{
		{
			filename: "foo.toml",
			body:     "name = \"bar\"\ncommand = \"uvx\"\n",
			wantErr:  `must match filename stem`,
		},
		{
			filename: "foo.toml",
			body:     "name = \"foo\"\ncommand = \"uvx\"\nurl = \"https://example.com\"\n",
			wantErr:  `mutually exclusive`,
		},
		{
			filename: "foo.toml",
			body:     "name = \"foo\"\nurl = \"https://example.com\"\nargs = [\"x\"]\n",
			wantErr:  `http server may not set args or env`,
		},
		{
			filename: "bad_name.toml",
			body:     "name = \"bad_name\"\ncommand = \"uvx\"\n",
			wantErr:  `invalid server name`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.wantErr, func(t *testing.T) {
			dir := t.TempDir()
			mustWriteFile(t, filepath.Join(dir, tt.filename), tt.body)
			_, err := LoadMCPDir(dir, "city", nil)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("LoadMCPDir error=%v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestMergeMCPDirsLaterWins(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	override := t.TempDir()
	mustWriteFile(t, filepath.Join(base, "foo.toml"), "name = \"foo\"\ncommand = \"uvx\"\n")
	mustWriteFile(t, filepath.Join(override, "foo.toml"), "name = \"foo\"\nurl = \"https://example.com\"\n")
	mustWriteFile(t, filepath.Join(override, "bar.toml"), "name = \"bar\"\ncommand = \"node\"\n")

	cat, err := MergeMCPDirs([]MCPDirSource{
		{Dir: base, Label: "base"},
		{Dir: override, Label: "override"},
	}, nil)
	if err != nil {
		t.Fatalf("MergeMCPDirs: %v", err)
	}
	if len(cat.Servers) != 2 {
		t.Fatalf("len(Servers)=%d, want 2", len(cat.Servers))
	}
	if got := cat.ByName["foo"].Layer; got != "override" {
		t.Fatalf("foo.Layer=%q, want override", got)
	}
	if len(cat.Shadows) != 1 || cat.Shadows[0].Winner != "override" || cat.Shadows[0].Loser != "base" {
		t.Fatalf("Shadows=%v, want override shadow", cat.Shadows)
	}
}

func TestNormalizeMCPServerStableMapOrder(t *testing.T) {
	t.Parallel()

	server := MCPServer{
		Name:      "foo",
		Transport: MCPTransportStdio,
		Command:   "uvx",
		Args:      []string{"b", "a"},
		Env: map[string]string{
			"Z": "2",
			"A": "1",
		},
		Headers: map[string]string{
			"Y": "2",
			"X": "1",
		},
	}
	got := NormalizeMCPServer(server)
	want := NormalizedMCPServer{
		Name:      "foo",
		Transport: MCPTransportStdio,
		Command:   "uvx",
		Args:      []string{"b", "a"},
		Env:       []MCPKV{{Key: "A", Value: "1"}, {Key: "Z", Value: "2"}},
		Headers:   []MCPKV{{Key: "X", Value: "1"}, {Key: "Y", Value: "2"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeMCPServer()=%#v, want %#v", got, want)
	}
}

func TestRuntimeMCPServersPreservesTransport(t *testing.T) {
	t.Parallel()

	got := RuntimeMCPServers([]MCPServer{
		{Name: "stdio", Transport: MCPTransportStdio, Command: "uvx"},
		{Name: "http", Transport: MCPTransportHTTP, URL: "https://example.test/http"},
		{Name: "sse", Transport: MCPTransportSSE, URL: "https://example.test/sse"},
	})
	want := []runtime.MCPServerConfig{
		{Name: "http", Transport: runtime.MCPTransportHTTP, URL: "https://example.test/http"},
		{Name: "sse", Transport: runtime.MCPTransportSSE, URL: "https://example.test/sse"},
		{Name: "stdio", Transport: runtime.MCPTransportStdio, Command: "uvx"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RuntimeMCPServers()=%#v, want %#v", got, want)
	}
}

func TestMCPTemplateDataUsesBackingTemplateName(t *testing.T) {
	t.Parallel()

	agent := &config.Agent{
		Name: "worker",
		Dir:  "rig-a",
		Env:  map[string]string{"TOKEN": "abc"},
	}
	got := MCPTemplateData(&config.City{}, "/tmp/city", agent, "rig-a/worker-7", "/tmp/work", config.QueryTopology{})
	if got["AgentName"] != "rig-a/worker-7" {
		t.Fatalf("AgentName = %q, want %q", got["AgentName"], "rig-a/worker-7")
	}
	if got["TemplateName"] != "rig-a/worker" {
		t.Fatalf("TemplateName = %q, want %q", got["TemplateName"], "rig-a/worker")
	}
	if got["TOKEN"] != "abc" {
		t.Fatalf("TOKEN = %q, want abc", got["TOKEN"])
	}
	for _, key := range []string{"AssignedInProgressQuery", "AssignedReadyQuery", "RoutedPoolQuery"} {
		if got[key] == "" {
			t.Fatalf("%s = empty, want template data query value", key)
		}
	}
	if strings.Contains(got["AssignedReadyQuery"], "gc.routed_to") {
		t.Fatalf("AssignedReadyQuery includes routed pool demand: %q", got["AssignedReadyQuery"])
	}
	if !strings.Contains(got["RoutedPoolQuery"], "gc.routed_to") {
		t.Fatalf("RoutedPoolQuery missing routed pool demand: %q", got["RoutedPoolQuery"])
	}
}

func TestMCPTemplateDataUsesPoolNameForPoolInstances(t *testing.T) {
	t.Parallel()

	agent := &config.Agent{
		Name:     "worker-3",
		PoolName: "worker",
	}
	got := MCPTemplateData(&config.City{}, "/tmp/city", agent, "worker-3", "/tmp/work", config.QueryTopology{})
	if got["TemplateName"] != "worker" {
		t.Fatalf("TemplateName = %q, want %q", got["TemplateName"], "worker")
	}
}

func TestMCPTemplateDataUsesBD105WorkQuery(t *testing.T) {
	t.Parallel()

	cfg := &config.City{
		Beads: config.BeadsConfig{BDCompatibility: config.BeadsBDCompatibility105},
	}
	agent := &config.Agent{Name: "worker"}

	got := MCPTemplateData(cfg, "/tmp/city", agent, "worker", "/tmp/work", config.QueryTopology{})
	if !strings.Contains(got["WorkQuery"], "bd ready --include-ephemeral") {
		t.Fatalf("WorkQuery = %q, want bd-1.0.5 ephemeral-ready probe", got["WorkQuery"])
	}
}

func TestMCPTemplateDataCityName(t *testing.T) {
	t.Parallel()

	agent := &config.Agent{Name: "worker"}
	for _, tc := range []struct {
		name  string
		cfg   *config.City
		agent *config.Agent
		want  string
	}{
		{"basename fallback", &config.City{}, agent, "city"},
		{"workspace name", &config.City{Workspace: config.Workspace{Name: "declared"}}, agent, "declared"},
		{"site-bound name", &config.City{ResolvedWorkspaceName: "bound", Workspace: config.Workspace{Name: "declared"}}, agent, "bound"},
		{"no agent", &config.City{ResolvedWorkspaceName: "bound"}, nil, "bound"},
	} {
		got := MCPTemplateData(tc.cfg, "/tmp/city", tc.agent, "worker", "/tmp/work", config.QueryTopology{})
		if got["CityName"] != tc.want {
			t.Errorf("%s: CityName = %q, want %q", tc.name, got["CityName"], tc.want)
		}
	}
}

func TestEffectiveMCPForSessionExpandsCityName(t *testing.T) {
	t.Parallel()

	packDir := t.TempDir()
	mcpDir := filepath.Join(packDir, "mcp")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(mcp): %v", err)
	}
	source := `name = "kb"
url = "http://127.0.0.1:8372/v0/city/{{.CityName}}/svc/kb/mcp"
`
	if err := os.WriteFile(filepath.Join(mcpDir, "kb.template.toml"), []byte(source), 0o644); err != nil {
		t.Fatalf("WriteFile(kb.template.toml): %v", err)
	}

	cfg := &config.City{
		ResolvedWorkspaceName:   "my-city",
		BootstrapImportPackDirs: []string{packDir},
	}
	cityPath := filepath.Join(t.TempDir(), "other-dir")
	catalog, err := EffectiveMCPForSession(cfg, cityPath, &config.Agent{Name: "worker"}, "worker", t.TempDir(), config.QueryTopology{})
	if err != nil {
		t.Fatalf("EffectiveMCPForSession: %v", err)
	}
	if len(catalog.Servers) != 1 || catalog.Servers[0].Name != "kb" {
		t.Fatalf("Servers = %+v, want only kb", catalog.Servers)
	}
	if got, want := catalog.Servers[0].URL, "http://127.0.0.1:8372/v0/city/my-city/svc/kb/mcp"; got != want {
		t.Fatalf("kb URL = %q, want %q", got, want)
	}
}

func TestMCPTemplateDataPreservesBranchAlias(t *testing.T) {
	t.Parallel()

	agent := &config.Agent{Name: "worker"}
	got := MCPTemplateData(&config.City{}, "/tmp/city", agent, "worker-1", "", config.QueryTopology{})
	if got["Branch"] == "" {
		t.Fatal("Branch = empty, want default branch alias")
	}
	if got["Branch"] != got["DefaultBranch"] {
		t.Fatalf("Branch = %q, want %q", got["Branch"], got["DefaultBranch"])
	}
}

// installRecordingGit puts a fake git first on PATH. Every invocation appends
// its argv to the returned log, and `git symbolic-ref` answers with
// refs/remotes/origin/<originHead> so a DefaultBranch probe is observable in
// rendered output.
func installRecordingGit(t *testing.T, originHead string) string {
	t.Helper()
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git-calls.log")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> \"$GC_TEST_GIT_LOG\"\n" +
		"if [ \"$1\" = symbolic-ref ]; then echo refs/remotes/origin/" + originHead + "; fi\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("GC_TEST_GIT_LOG", logPath)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got, err := exec.LookPath("git"); err != nil || got != filepath.Join(binDir, "git") {
		t.Fatalf("git on PATH = %q (%v), want fake in %s", got, err, binDir)
	}
	return logPath
}

func readGitCalls(t *testing.T, logPath string) string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read fake git log: %v", err)
	}
	return string(data)
}

// The default-branch probe forks git up to three times per call and its only
// consumer is .template.toml expansion, so a catalog with no template file —
// including one with no MCP sources at all — must not pay for it.
func TestEffectiveMCPForSessionSkipsBranchProbeWithoutTemplateServers(t *testing.T) {
	packDir := t.TempDir()
	mustWriteFile(t, filepath.Join(packDir, "mcp", "plain.toml"), `
name = "plain"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(packDir, "mcp", "README.md"), "not an MCP definition")

	for _, tc := range []struct {
		name        string
		cfg         *config.City
		wantServers []string
	}{
		{name: "no sources", cfg: &config.City{}},
		{name: "empty source dir", cfg: &config.City{PackMCPDir: filepath.Join(t.TempDir(), "mcp")}},
		{
			name:        "plain server only",
			cfg:         &config.City{BootstrapImportPackDirs: []string{packDir}},
			wantServers: []string{"plain"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitLog := installRecordingGit(t, "trunk")
			catalog, err := EffectiveMCPForSession(tc.cfg, t.TempDir(), &config.Agent{Name: "worker"}, "worker", t.TempDir(), config.QueryTopology{})
			if err != nil {
				t.Fatalf("EffectiveMCPForSession: %v", err)
			}
			var names []string
			for _, server := range catalog.Servers {
				names = append(names, server.Name)
			}
			if !reflect.DeepEqual(names, tc.wantServers) {
				t.Fatalf("servers = %v, want %v", names, tc.wantServers)
			}
			if calls := readGitCalls(t, gitLog); calls != "" {
				t.Fatalf("catalog without template servers probed git:\n%s", calls)
			}
		})
	}
}

func TestEffectiveMCPForSessionTemplateServerStillExpandsDefaultBranch(t *testing.T) {
	packDir := t.TempDir()
	mustWriteFile(t, filepath.Join(packDir, "mcp", "plain.toml"), `
name = "plain"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(packDir, "mcp", "branchy.template.toml"), `
name = "branchy"
command = "uvx"
args = ["--branch", "{{.DefaultBranch}}", "--alias", "{{.Branch}}", "--agent", "{{.AgentName}}"]
`)
	gitLog := installRecordingGit(t, "trunk")

	catalog, err := EffectiveMCPForSession(&config.City{BootstrapImportPackDirs: []string{packDir}}, t.TempDir(), &config.Agent{Name: "worker"}, "worker-1", t.TempDir(), config.QueryTopology{})
	if err != nil {
		t.Fatalf("EffectiveMCPForSession: %v", err)
	}
	server, ok := catalog.ByName["branchy"]
	if !ok {
		t.Fatalf("missing branchy server in %#v", catalog.ByName)
	}
	want := []string{"--branch", "trunk", "--alias", "trunk", "--agent", "worker-1"}
	if !reflect.DeepEqual(server.Args, want) {
		t.Fatalf("branchy args = %v, want %v", server.Args, want)
	}
	if _, ok := catalog.ByName["plain"]; !ok {
		t.Fatalf("missing plain server in %#v", catalog.ByName)
	}
	if calls := readGitCalls(t, gitLog); strings.Count(calls, "symbolic-ref") != 1 {
		t.Fatalf("git calls = %q, want exactly one default-branch probe", calls)
	}
}

func TestMCPPackSourcesForAgentOrdersAndDedupes(t *testing.T) {
	t.Parallel()

	cfg := &config.City{
		BootstrapImportPackDirs: []string{"/packs/bootstrap", "/packs/shared"},
		ImplicitImportPackDirs:  []string{"/packs/implicit"},
		ExplicitImportPackDirs:  []string{"/packs/shared", "/packs/import"},
		PackGraphOnlyDirs:       []string{"/packs/city"},
		PackMCPDir:              "/packs/city/mcp",
		RigImportPackDirs: map[string][]string{
			"rig": {"/packs/shared", "/packs/rig-import"},
		},
		RigPackGraphOnlyDirs: map[string][]string{
			"rig": {"/packs/rig"},
		},
	}
	agent := &config.Agent{
		Dir:    "rig",
		MCPDir: "/packs/agent/mcp",
	}

	got := MCPPackSourcesForAgent(cfg, agent)
	want := []MCPDirSource{
		{Dir: "/packs/bootstrap/mcp", Label: "bootstrap", Origin: "bootstrap"},
		{Dir: "/packs/implicit/mcp", Label: "implicit", Origin: "implicit"},
		{Dir: "/packs/import/mcp", Label: "import", Origin: "import"},
		{Dir: "/packs/city/mcp", Label: "city", Origin: "city"},
		{Dir: "/packs/shared/mcp", Label: "rig-import", Origin: "rig-import"},
		{Dir: "/packs/rig-import/mcp", Label: "rig-import", Origin: "rig-import"},
		{Dir: "/packs/rig/mcp", Label: "rig", Origin: "rig"},
		{Dir: "/packs/agent/mcp", Label: "agent", Origin: "agent"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MCPPackSourcesForAgent()=%#v, want %#v", got, want)
	}
}

func TestEffectiveMCPForAgent_ExplicitImportBeatsShadowedImplicit(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	implicitCacheDir := config.GlobalRepoCachePath(gcHome, "github.com/someone/custom-pack", "zzzz999")
	if err := os.MkdirAll(filepath.Join(implicitCacheDir, "mcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(implicitCacheDir, "pack.toml"), `
[pack]
name = "custom-pack"
schema = 1
`)
	mustWriteFile(t, filepath.Join(implicitCacheDir, "mcp", "shared.toml"), `
name = "shared"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(gcHome, "implicit-import.toml"), `
schema = 1

[imports.custom]
source = "github.com/someone/custom-pack"
version = "1.0.0"
commit = "zzzz999"
`)

	cityDir := t.TempDir()
	explicitDir := filepath.Join(cityDir, "packs", "explicit-custom")
	if err := os.MkdirAll(filepath.Join(explicitDir, "mcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, filepath.Join(explicitDir, "pack.toml"), `
[pack]
name = "explicit-custom"
schema = 1
`)
	mustWriteFile(t, filepath.Join(explicitDir, "mcp", "shared.toml"), `
name = "shared"
command = "node"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[imports.custom]
source = "./packs/explicit-custom"

[[agent]]
name = "mayor"
scope = "city"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.ImplicitImportBindings["custom"] {
		t.Fatalf("ImplicitImportBindings[custom]=true, want false for shadowed explicit import")
	}

	var mayor *config.Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "mayor" && cfg.Agents[i].BindingName == "" {
			mayor = &cfg.Agents[i]
			break
		}
	}
	if mayor == nil {
		t.Fatal("missing mayor agent")
	}

	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Layer != "import" {
		t.Fatalf("shared.Layer=%q, want import", server.Layer)
	}
	if server.Command != "node" {
		t.Fatalf("shared.Command=%q, want node", server.Command)
	}
}

func TestEffectiveMCPForAgent_BootstrapLayerIncluded(t *testing.T) {
	coreCacheDir := t.TempDir()
	mustWriteFile(t, filepath.Join(coreCacheDir, "pack.toml"), `
[pack]
name = "core"
schema = 1
`)
	mustWriteFile(t, filepath.Join(coreCacheDir, "mcp", "bootstrap.toml"), `
name = "bootstrap"
command = "uvx"
`)

	cfg := &config.City{
		BootstrapImportPackDirs: []string{coreCacheDir},
		BootstrapImportMCPBindings: map[string]string{
			coreCacheDir: "core",
		},
		Agents: []config.Agent{{
			Name:  "mayor",
			Scope: "city",
		}},
	}

	mayor := mustFindAgent(t, cfg, "mayor")
	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["bootstrap"]
	if !ok {
		t.Fatalf("missing bootstrap server in %#v", catalog.ByName)
	}
	if server.Layer != "bootstrap" {
		t.Fatalf("bootstrap.Layer=%q, want bootstrap", server.Layer)
	}
}

func TestEffectiveMCPForAgent_CityGraphBeatsExplicitImport(t *testing.T) {
	cityDir := t.TempDir()
	baseDir := filepath.Join(cityDir, "packs", "base")
	importDir := filepath.Join(cityDir, "packs", "extra")
	mustWriteFile(t, filepath.Join(baseDir, "pack.toml"), `
[pack]
name = "base"
schema = 1
`)
	mustWriteFile(t, filepath.Join(baseDir, "mcp", "shared.toml"), `
name = "shared"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(importDir, "pack.toml"), `
[pack]
name = "extra"
schema = 1
`)
	mustWriteFile(t, filepath.Join(importDir, "mcp", "shared.toml"), `
name = "shared"
command = "node"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"
includes = ["packs/base"]

[imports.extra]
source = "./packs/extra"

[[agent]]
name = "mayor"
scope = "city"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	mayor := mustFindAgent(t, cfg, "mayor")
	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Layer != "city" {
		t.Fatalf("shared.Layer=%q, want city", server.Layer)
	}
	if server.Command != "uvx" {
		t.Fatalf("shared.Command=%q, want uvx", server.Command)
	}
}

func TestEffectiveMCPForAgent_ExplicitImportBindingOrderFirstWins(t *testing.T) {
	cityDir := t.TempDir()
	alphaDir := filepath.Join(cityDir, "packs", "alpha")
	betaDir := filepath.Join(cityDir, "packs", "beta")
	mustWriteFile(t, filepath.Join(alphaDir, "pack.toml"), `
[pack]
name = "alpha"
schema = 1
`)
	mustWriteFile(t, filepath.Join(alphaDir, "mcp", "shared.toml"), `
name = "shared"
command = "alpha"
`)
	mustWriteFile(t, filepath.Join(betaDir, "pack.toml"), `
[pack]
name = "beta"
schema = 1
`)
	mustWriteFile(t, filepath.Join(betaDir, "mcp", "shared.toml"), `
name = "shared"
command = "beta"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[imports.alpha]
source = "./packs/alpha"

[imports.beta]
source = "./packs/beta"

[[agent]]
name = "mayor"
scope = "city"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	mayor := mustFindAgent(t, cfg, "mayor")
	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Command != "alpha" {
		t.Fatalf("shared.Command=%q, want alpha", server.Command)
	}
	if server.Origin != "import:alpha" {
		t.Fatalf("shared.Origin=%q, want import:alpha", server.Origin)
	}
}

func TestEffectiveMCPForAgent_ExplicitImportBindingOrderFirstWinsAcrossSharedDependency(t *testing.T) {
	cityDir := t.TempDir()
	alphaDir := filepath.Join(cityDir, "packs", "alpha")
	betaDir := filepath.Join(cityDir, "packs", "beta")
	sharedDir := filepath.Join(cityDir, "packs", "shared")
	mustWriteFile(t, filepath.Join(alphaDir, "pack.toml"), `
[pack]
name = "alpha"
schema = 1

[imports.shared]
source = "../shared"
`)
	mustWriteFile(t, filepath.Join(betaDir, "pack.toml"), `
[pack]
name = "beta"
schema = 1

[imports.shared]
source = "../shared"
`)
	mustWriteFile(t, filepath.Join(betaDir, "mcp", "shared.toml"), `
name = "shared"
command = "beta"
`)
	mustWriteFile(t, filepath.Join(sharedDir, "pack.toml"), `
[pack]
name = "shared"
schema = 1
`)
	mustWriteFile(t, filepath.Join(sharedDir, "mcp", "shared.toml"), `
name = "shared"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[imports.alpha]
source = "./packs/alpha"

[imports.beta]
source = "./packs/beta"

[[agent]]
name = "mayor"
scope = "city"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	mayor := mustFindAgent(t, cfg, "mayor")
	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Command != "uvx" {
		t.Fatalf("shared.Command=%q, want uvx from alpha's shared dependency", server.Command)
	}
	if server.Origin != "import:alpha" {
		t.Fatalf("shared.Origin=%q, want import:alpha", server.Origin)
	}
}

func TestEffectiveMCPForAgent_TransitiveFalseHidesNestedImportMCP(t *testing.T) {
	cityDir := t.TempDir()
	toolboxDir := filepath.Join(cityDir, "packs", "toolbox")
	utilDir := filepath.Join(cityDir, "packs", "util")
	mustWriteFile(t, filepath.Join(toolboxDir, "pack.toml"), `
[pack]
name = "toolbox"
schema = 1

[imports.util]
source = "../util"
`)
	mustWriteFile(t, filepath.Join(toolboxDir, "mcp", "direct.toml"), `
name = "direct"
command = "node"
`)
	mustWriteFile(t, filepath.Join(utilDir, "pack.toml"), `
[pack]
name = "util"
schema = 1
`)
	mustWriteFile(t, filepath.Join(utilDir, "mcp", "nested.toml"), `
name = "nested"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[imports.toolbox]
source = "./packs/toolbox"
transitive = false

[[agent]]
name = "mayor"
scope = "city"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	mayor := mustFindAgent(t, cfg, "mayor")
	catalog, err := EffectiveMCPForAgent(cfg, mayor, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	if _, ok := catalog.ByName["direct"]; !ok {
		t.Fatalf("missing direct server in %#v", catalog.ByName)
	}
	if _, ok := catalog.ByName["nested"]; ok {
		t.Fatalf("nested server should be hidden by transitive=false: %#v", catalog.ByName)
	}
}

func TestEffectiveMCPForAgent_RigGraphBeatsRigImport(t *testing.T) {
	cityDir := t.TempDir()
	baseDir := filepath.Join(cityDir, "packs", "rig-base")
	importDir := filepath.Join(cityDir, "packs", "rig-helper")
	mustWriteFile(t, filepath.Join(baseDir, "pack.toml"), `
[pack]
name = "rig-base"
schema = 1
`)
	mustWriteFile(t, filepath.Join(baseDir, "mcp", "shared.toml"), `
name = "shared"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(importDir, "pack.toml"), `
[pack]
name = "rig-helper"
schema = 1
`)
	mustWriteFile(t, filepath.Join(importDir, "mcp", "shared.toml"), `
name = "shared"
command = "node"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[[rigs]]
name = "proj"
path = "/tmp/proj"
includes = ["packs/rig-base"]

[rigs.imports.helper]
source = "./packs/rig-helper"

[[agent]]
name = "witness"
scope = "rig"
dir = "proj"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	witness := mustFindAgent(t, cfg, "proj/witness")
	catalog, err := EffectiveMCPForAgent(cfg, witness, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Layer != "rig" {
		t.Fatalf("shared.Layer=%q, want rig", server.Layer)
	}
	if server.Command != "uvx" {
		t.Fatalf("shared.Command=%q, want uvx", server.Command)
	}
}

func TestEffectiveMCPForAgent_RigGraphNestedImportBeatsRigImport(t *testing.T) {
	cityDir := t.TempDir()
	baseDir := filepath.Join(cityDir, "packs", "rig-base")
	nestedDir := filepath.Join(cityDir, "packs", "rig-nested")
	importDir := filepath.Join(cityDir, "packs", "rig-helper")
	mustWriteFile(t, filepath.Join(baseDir, "pack.toml"), `
[pack]
name = "rig-base"
schema = 1

[imports.nested]
source = "../rig-nested"
`)
	mustWriteFile(t, filepath.Join(nestedDir, "pack.toml"), `
[pack]
name = "rig-nested"
schema = 1
`)
	mustWriteFile(t, filepath.Join(nestedDir, "mcp", "shared.toml"), `
name = "shared"
command = "uvx"
`)
	mustWriteFile(t, filepath.Join(importDir, "pack.toml"), `
[pack]
name = "rig-helper"
schema = 1
`)
	mustWriteFile(t, filepath.Join(importDir, "mcp", "shared.toml"), `
name = "shared"
command = "node"
`)
	mustWriteFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "test-city"

[[rigs]]
name = "proj"
path = "/tmp/proj"
includes = ["packs/rig-base"]

[rigs.imports.helper]
source = "./packs/rig-helper"

[[agent]]
name = "witness"
scope = "rig"
dir = "proj"
`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	witness := mustFindAgent(t, cfg, "proj/witness")
	catalog, err := EffectiveMCPForAgent(cfg, witness, nil)
	if err != nil {
		t.Fatalf("EffectiveMCPForAgent: %v", err)
	}
	server, ok := catalog.ByName["shared"]
	if !ok {
		t.Fatalf("missing shared server in %#v", catalog.ByName)
	}
	if server.Layer != "rig" {
		t.Fatalf("shared.Layer=%q, want rig", server.Layer)
	}
	if server.Command != "uvx" {
		t.Fatalf("shared.Command=%q, want uvx", server.Command)
	}
}

func mustWriteFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

func mustFindAgent(t *testing.T, cfg *config.City, qualifiedName string) *config.Agent {
	t.Helper()
	for i := range cfg.Agents {
		if cfg.Agents[i].QualifiedName() == qualifiedName {
			return &cfg.Agents[i]
		}
	}
	t.Fatalf("missing agent %q in %#v", qualifiedName, cfg.Agents)
	return nil
}

func TestMCPCatalogFilterNarrowsEveryIndex(t *testing.T) {
	catalog, err := MergeMCPDirs([]MCPDirSource{
		{Dir: writeFilterTestMCPDir(t, map[string]string{"notes": `command = "uvx"`, "search": `url = "https://example.test/mcp"`}), Label: "city", Origin: "city"},
		{Dir: writeFilterTestMCPDir(t, map[string]string{"search": `url = "https://example.test/override"`}), Label: "import", Origin: "import:search"},
	}, nil)
	if err != nil {
		t.Fatalf("MergeMCPDirs: %v", err)
	}
	kept := catalog.Filter(func(server MCPServer) bool { return server.Transport == MCPTransportStdio })
	if len(kept.Servers) != 1 || kept.Servers[0].Name != "notes" {
		t.Fatalf("Servers = %+v, want notes only", kept.Servers)
	}
	if _, ok := kept.ByName["search"]; ok || len(kept.ByName) != 1 {
		t.Fatalf("ByName = %+v, want notes only", kept.ByName)
	}
	if len(kept.ByLayer["import"]) != 0 || len(kept.ByLayer["city"]) != 1 {
		t.Fatalf("ByLayer = %+v, want city:notes only", kept.ByLayer)
	}
	for _, name := range kept.RawOrder {
		if name != "notes" {
			t.Fatalf("RawOrder = %v, want notes only", kept.RawOrder)
		}
	}
	if len(kept.Shadows) != len(catalog.Shadows) || len(kept.Shadows) != 1 {
		t.Fatalf("Shadows = %+v, want the precedence record kept", kept.Shadows)
	}
	if len(catalog.Servers) != 2 {
		t.Fatalf("Filter mutated the source catalog: %+v", catalog.Servers)
	}
}

func writeFilterTestMCPDir(t *testing.T, servers map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range servers {
		if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte("name = \""+name+"\"\n"+body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
