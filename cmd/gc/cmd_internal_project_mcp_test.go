package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/supervisor"
)

func TestInternalProjectMCPProjectsGeminiConfigWithIdentityExpansion(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, "agents", "mayor"), 0o755); err != nil {
		t.Fatalf("MkdirAll(agents/mayor): %v", err)
	}

	cityToml := `[workspace]
provider = "gemini"

[beads]
provider = "file"

[providers.gemini]
command = "echo"
prompt_mode = "none"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "pack.toml"), []byte("[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".gc", "site.toml"), []byte("workspace_name = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(site.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "agents", "mayor", "agent.toml"), []byte("provider = \"gemini\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(agent.toml): %v", err)
	}
	writeMCPSource(t, filepath.Join(cityDir, "mcp", "notes.template.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]

[env]
AGENT = "{{.AgentName}}"
`)

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "project-mcp",
		"--agent", "mayor",
		"--identity", "rig/mayor-2",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	data, err := os.ReadFile(filepath.Join(workdir, ".gemini", "settings.json"))
	if err != nil {
		t.Fatalf("ReadFile(settings.json): %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal settings.json: %v", err)
	}
	mcpServers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers missing: %+v", doc)
	}
	notes, ok := mcpServers["notes"].(map[string]any)
	if !ok {
		t.Fatalf("notes server missing: %+v", mcpServers)
	}
	env, ok := notes["env"].(map[string]any)
	if !ok {
		t.Fatalf("notes env missing: %+v", notes)
	}
	if got := env["AGENT"]; got != "rig/mayor-2" {
		t.Fatalf("env.AGENT = %v, want rig/mayor-2", got)
	}
	if !strings.Contains(stdout.String(), "projected 1 MCP server") {
		t.Fatalf("stdout missing projection summary: %q", stdout.String())
	}

	gitignore, err := os.ReadFile(filepath.Join(workdir, ".gitignore"))
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	// gc ignores the file it projected, and only that file.
	if !strings.Contains(string(gitignore), "\n/.gemini/settings.json\n") || strings.Contains(string(gitignore), ".mcp.json") {
		t.Fatalf(".gitignore = %q, want only the projected /.gemini/settings.json", string(gitignore))
	}
}

func TestInternalProjectMCPCityNameUsesRegisteredName(t *testing.T) {
	for _, tc := range []struct {
		name         string
		registerName string
		want         string
	}{
		{name: "unregistered", want: "test-city"},
		{name: "registered alias", registerName: "alias-city", want: "alias-city"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			cityDir := t.TempDir()
			t.Setenv("GC_CITY", cityDir)
			t.Setenv("GC_HOME", t.TempDir())
			for _, dir := range []string{".gc", filepath.Join("agents", "mayor")} {
				if err := os.MkdirAll(filepath.Join(cityDir, dir), 0o755); err != nil {
					t.Fatalf("MkdirAll(%s): %v", dir, err)
				}
			}
			for path, content := range map[string]string{
				"city.toml": `[workspace]
provider = "gemini"

[beads]
provider = "file"

[providers.gemini]
command = "echo"
prompt_mode = "none"
`,
				"pack.toml":                                    "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n",
				filepath.Join(".gc", "site.toml"):              "workspace_name = \"test-city\"\n",
				filepath.Join("agents", "mayor", "agent.toml"): "provider = \"gemini\"\n",
			} {
				if err := os.WriteFile(filepath.Join(cityDir, path), []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s): %v", path, err)
				}
			}
			writeMCPSource(t, filepath.Join(cityDir, "mcp", "notes.template.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]

[env]
CITY = "{{.CityName}}"
`)
			if tc.registerName != "" {
				if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityDir, tc.registerName); err != nil {
					t.Fatalf("Register: %v", err)
				}
			}

			workdir := t.TempDir()
			var stdout, stderr bytes.Buffer
			code := run([]string{
				"internal", "project-mcp",
				"--agent", "mayor",
				"--workdir", workdir,
			}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
			}

			data, err := os.ReadFile(filepath.Join(workdir, ".gemini", "settings.json"))
			if err != nil {
				t.Fatalf("ReadFile(settings.json): %v", err)
			}
			var doc struct {
				MCPServers map[string]struct {
					Env map[string]string `json:"env"`
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("unmarshal settings.json: %v", err)
			}
			if got := doc.MCPServers["notes"].Env["CITY"]; got != tc.want {
				t.Fatalf("env.CITY = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInternalProjectMCPProjectsCursorConfig(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, "agents", "worker"), 0o755); err != nil {
		t.Fatalf("MkdirAll(agents/worker): %v", err)
	}

	cityToml := `[workspace]
provider = "cursor"

[beads]
provider = "file"

[providers.cursor]
command = "echo"
prompt_mode = "none"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "pack.toml"), []byte("[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".gc", "site.toml"), []byte("workspace_name = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(site.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "agents", "worker", "agent.toml"), []byte("provider = \"cursor\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(agent.toml): %v", err)
	}
	writeMCPSource(t, filepath.Join(cityDir, "mcp", "notes.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]
`)

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "project-mcp",
		"--agent", "worker",
		"--identity", "worker-2",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	data, err := os.ReadFile(filepath.Join(workdir, ".cursor", "mcp.json"))
	if err != nil {
		t.Fatalf("ReadFile(.cursor/mcp.json): %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal .cursor/mcp.json: %v", err)
	}
	mcpServers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers missing: %+v", doc)
	}
	notes, ok := mcpServers["notes"].(map[string]any)
	if !ok {
		t.Fatalf("notes server missing: %+v", mcpServers)
	}
	if got := notes["command"]; got != "uvx" {
		t.Fatalf("notes.command = %v, want uvx", got)
	}
	if !strings.Contains(stdout.String(), "projected 1 MCP server") {
		t.Fatalf("stdout missing projection summary: %q", stdout.String())
	}

	gitignore, err := os.ReadFile(filepath.Join(workdir, ".gitignore"))
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if !strings.Contains(string(gitignore), "\n/.cursor/mcp.json\n") {
		t.Fatalf(".gitignore missing cursor MCP target:\n%s", string(gitignore))
	}
}

func TestInternalProjectMCPProjectsAntigravityWorkspaceConfig(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, "agents", "worker"), 0o755); err != nil {
		t.Fatalf("MkdirAll(agents/worker): %v", err)
	}

	cityToml := `[workspace]
provider = "antigravity"

[beads]
provider = "file"

[providers.antigravity]
command = "echo"
prompt_mode = "none"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "pack.toml"), []byte("[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, ".gc", "site.toml"), []byte("workspace_name = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(site.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "agents", "worker", "agent.toml"), []byte("provider = \"antigravity\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(agent.toml): %v", err)
	}
	writeMCPSource(t, filepath.Join(cityDir, "mcp", "notes.toml"), `
name = "notes"
command = "uvx"
args = ["notes-mcp"]
`)

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "project-mcp",
		"--agent", "worker",
		"--identity", "worker-2",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	data, err := os.ReadFile(filepath.Join(workdir, ".agents", "mcp_config.json"))
	if err != nil {
		t.Fatalf("ReadFile(.agents/mcp_config.json): %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal .agents/mcp_config.json: %v", err)
	}
	mcpServers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers missing: %+v", doc)
	}
	notes, ok := mcpServers["notes"].(map[string]any)
	if !ok {
		t.Fatalf("notes server missing: %+v", mcpServers)
	}
	if got := notes["command"]; got != "uvx" {
		t.Fatalf("notes.command = %v, want uvx", got)
	}
	if !strings.Contains(stdout.String(), "projected 1 MCP server") {
		t.Fatalf("stdout missing projection summary: %q", stdout.String())
	}

	gitignore, err := os.ReadFile(filepath.Join(workdir, ".gitignore"))
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if !strings.Contains(string(gitignore), ".agents/mcp_config.json") {
		t.Fatalf(".gitignore missing antigravity MCP target:\n%s", string(gitignore))
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "mcp_config.json")); !os.IsNotExist(err) {
		t.Fatalf("projection must not write the user-level ~/.gemini/config/mcp_config.json, stat err = %v", err)
	}
}

func TestInternalProjectMCPMissingFlags(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	code := run([]string{"internal", "project-mcp", "--workdir", t.TempDir()}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected missing-agent failure, stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "--agent is required") {
		t.Fatalf("stderr missing --agent error: %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"internal", "project-mcp", "--agent", "mayor"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected missing-workdir failure, stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "--workdir is required") {
		t.Fatalf("stderr missing --workdir error: %q", stderr.String())
	}
}
