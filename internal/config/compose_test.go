package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/builtinpacks"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestLoadWithIncludes_NoIncludes(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "mayor"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("Agents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if prov.Root != "/city/city.toml" {
		t.Errorf("Root = %q, want %q", prov.Root, "/city/city.toml")
	}
	if len(prov.Sources) != 1 {
		t.Errorf("len(Sources) = %d, want 1", len(prov.Sources))
	}
	if other := warningsExcludingV1Surfaces(prov.Warnings); len(other) != 0 {
		t.Errorf("unexpected non-v1-surface warnings: %v", other)
	}
	// Include should be cleared from the result.
	if cfg.Include != nil {
		t.Errorf("Include should be nil, got %v", cfg.Include)
	}
}

func TestLoadWithIncludesDefaultsFormulaV2Enabled(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if !cfg.Daemon.FormulaV2Enabled() {
		t.Fatal("Daemon.FormulaV2 = false, want true when formula_v2 is omitted")
	}
}

func TestLoadWithIncludesPreservesExplicitFormulaV2False(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[daemon]
formula_v2 = false
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Daemon.FormulaV2Enabled() {
		t.Fatal("Daemon.FormulaV2 = true, want explicit false")
	}
}

func TestLoadWithIncludesPreservesExplicitFormulaV2FalseAcrossDaemonFragment(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["fragment.toml"]

[workspace]
name = "test"

[daemon]
formula_v2 = false
`)
	fs.Files["/city/fragment.toml"] = []byte(`
[daemon]
patrol_interval = "1m"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Daemon.FormulaV2Enabled() {
		t.Fatal("Daemon.FormulaV2 = true, want root explicit false to survive daemon fragment")
	}
	if cfg.Daemon.PatrolInterval != "1m" {
		t.Fatalf("Daemon.PatrolInterval = %q, want fragment field", cfg.Daemon.PatrolInterval)
	}
}

// TestComposeDaemonFragmentPreservesSessionReconciler pins that a fragment
// defining any other [daemon] key does not silently reset the switch (a
// fragment's [daemon] replaces the whole struct), while a fragment that sets
// the key itself wins.
func TestComposeDaemonFragmentPreservesSessionReconciler(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fragment string
		want     string
	}{
		{name: "fragment sets another daemon key", fragment: "[daemon]\npatrol_interval = \"1m\"\n", want: "v2"},
		{name: "fragment sets the switch", fragment: "[daemon]\nsession_reconciler = \"legacy\"\n", want: "legacy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(`
include = ["fragment.toml"]

[workspace]
name = "test"

[daemon]
session_reconciler = "v2"
`)
			fs.Files["/city/fragment.toml"] = []byte(tc.fragment)
			cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			if got := cfg.Daemon.SessionReconciler; got != tc.want {
				t.Fatalf("Daemon.SessionReconciler = %q, want %q", got, tc.want)
			}
		})
	}
}

// The work ladder's rollback switch survives a fragment that defines
// another [daemon] key, as session_reconciler does.
func TestComposeDaemonFragmentPreservesWorkLadder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fragment string
		want     string
	}{
		{name: "fragment sets another daemon key", fragment: "[daemon]\npatrol_interval = \"1m\"\n", want: "off"},
		{name: "fragment sets the switch", fragment: "[daemon]\nwork_ladder = \"on\"\n", want: "on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(`
include = ["fragment.toml"]

[workspace]
name = "test"

[daemon]
work_ladder = "off"
`)
			fs.Files["/city/fragment.toml"] = []byte(tc.fragment)
			cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			if got := cfg.Daemon.WorkLadder; got != tc.want {
				t.Fatalf("Daemon.WorkLadder = %q, want %q", got, tc.want)
			}
		})
	}
}

// A [daemon] work_ladder value other than "on" or "off" loads with a
// warning naming it: "false" or "disabled" keep the ladder on.
func TestWorkLadderUnknownValueWarns(t *testing.T) {
	for raw, warn := range map[string]bool{"on": false, "off": false, "OFF": false, "false": true, "disabled": true} {
		fs := fsys.NewFake()
		fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"test\"\n\n[daemon]\nwork_ladder = \"" + raw + "\"\n")
		cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
		if err != nil {
			t.Fatalf("%s: LoadWithIncludes: %v", raw, err)
		}
		got := false
		for _, w := range prov.Warnings {
			if strings.Contains(w, "work_ladder") {
				got = true
			}
		}
		if got != warn {
			t.Errorf("work_ladder = %q: warned %v, want %v (%v)", raw, got, warn, prov.Warnings)
		}
		if raw == "false" && !cfg.Daemon.WorkLadderEnabled() {
			t.Error(`"false" turned the ladder off`)
		}
	}
}

func TestLoadWithIncludes_InvalidProviderChainFailsLoad(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[providers.bad]
base = "provider:missing"
command = "bad"
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected LoadWithIncludes to fail for invalid provider chain")
	}
	if !strings.Contains(err.Error(), `provider cache build failed`) ||
		!strings.Contains(err.Error(), `provider "bad"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadWithIncludes_MissingExplicitProviderReferenceFails(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
provider = "claude"

[[agent]]
name = "worker"
provider = "codex"
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected LoadWithIncludes to fail for missing explicit provider references")
	}
	msg := err.Error()
	for _, want := range []string{
		`provider catalog is missing referenced providers`,
		`workspace.provider "claude": add [providers.claude] base = "builtin:claude"`,
		`agent "worker": provider "codex": add [providers.codex] base = "builtin:codex"`,
		`gc doctor --fix`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, missing %q", msg, want)
		}
	}
}

func TestLoadWithIncludes_ImportedProviderSatisfiesReference(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
provider = "claude"

[imports.local]
source = "packs/local"
`)
	fs.Files["/city/packs/local/pack.toml"] = []byte(`
[pack]
name = "local"
schema = 2

[providers.claude]
base = "builtin:claude"
`)

	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if _, ok := cfg.Providers["claude"]; !ok {
		t.Fatalf("imported provider missing from composed config: %v", cfg.Providers)
	}
}

func TestLoadWithIncludes_RootPackDefaultRigImportsPreserveOrder(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[defaults.rig.imports.z-pack]
source = "packs/z-pack"

[defaults.rig.imports.a-pack]
source = "packs/a-pack"

[defaults.rig.imports.city-local]
source = "packs/city-local"
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "test"
schema = 2
`)

	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if got := cfg.DefaultRigImportOrder; !reflect.DeepEqual(got, []string{"z-pack", "a-pack", "city-local"}) {
		t.Fatalf("DefaultRigImportOrder = %v, want [z-pack a-pack city-local]", got)
	}
	if got := cfg.DefaultRigImports["z-pack"].Source; got != "packs/z-pack" {
		t.Fatalf("DefaultRigImports[z-pack].Source = %q, want packs/z-pack", got)
	}
}

func TestLoadWithIncludes_SkipsSystemPackWhenReachableFromRootImport(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	write("city.toml", `
[workspace]
name = "test"
`)
	write("pack.toml", `
[pack]
name = "test"
schema = 2

[imports.gs]
source = "./packs/gastown"
`)
	write("packs/gastown/pack.toml", `
[pack]
name = "gastown"
schema = 2
includes = ["../maintenance"]

[[agent]]
name = "mayor"
scope = "city"
`)
	write("packs/maintenance/pack.toml", `
[pack]
name = "maintenance"
schema = 2

[[agent]]
name = "dog"
scope = "city"
`)
	write("system/maintenance/pack.toml", `
[pack]
name = "maintenance"
schema = 2

[[agent]]
name = "dog"
scope = "city"
`)

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"), filepath.Join(dir, "system", "maintenance"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	found := map[string]bool{}
	for _, a := range explicitAgents(cfg.Agents) {
		found[a.QualifiedName()] = true
	}
	if !found["gs.mayor"] {
		t.Fatalf("missing gs.mayor: %v", found)
	}
	if !found["gs.dog"] {
		t.Fatalf("missing gs.dog from imported maintenance closure: %v", found)
	}
	if found["dog"] {
		t.Fatalf("system maintenance should have been skipped when root import already reaches maintenance: %v", found)
	}
}

func TestLoadWithIncludes_CityPackSchema2(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "test"
schema = 2

[[agent]]
name = "mayor"
`)

	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("Agents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if len(prov.Sources) != 2 {
		t.Errorf("len(Sources) = %d, want 2", len(prov.Sources))
	}
	if prov.Agents["mayor"] != "/city/pack.toml" {
		t.Errorf("mayor source = %q, want /city/pack.toml", prov.Agents["mayor"])
	}
}

func TestLoadWithIncludes_ConcatAgents(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["agents/workers.toml"]

[workspace]
name = "test"

[[agent]]
name = "mayor"
`)
	fs.Files["/city/agents/workers.toml"] = []byte(`
[[agent]]
name = "worker"
dir = "project"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 2 {
		t.Fatalf("len(explicit Agents) = %d, want 2", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("Agents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if explicit[1].Name != "worker" {
		t.Errorf("Agents[1].Name = %q, want %q", explicit[1].Name, "worker")
	}
	if explicit[1].Dir != "project" {
		t.Errorf("Agents[1].Dir = %q, want %q", explicit[1].Dir, "project")
	}

	// Provenance.
	if prov.Agents["mayor"] != "/city/city.toml" {
		t.Errorf("mayor source = %q, want root", prov.Agents["mayor"])
	}
	if prov.Agents["project/worker"] != "/city/agents/workers.toml" {
		t.Errorf("worker source = %q, want fragment", prov.Agents["project/worker"])
	}
	if len(prov.Sources) != 2 {
		t.Errorf("len(Sources) = %d, want 2", len(prov.Sources))
	}
}

func TestLoadWithIncludes_AgentDefaultsAliasFragment(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["defaults.toml"]

[workspace]
name = "test"

[[agent]]
name = "mayor"
`)
	fs.Files["/city/defaults.toml"] = []byte(`
[agents]
default_sling_formula = "mol-focus-review"
append_fragments = ["command-glossary"]
skills = ["shared-skill", "common-skill"]
mcp = ["shared-mcp", "common-mcp"]
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.AgentDefaults.DefaultSlingFormula != "mol-focus-review" {
		t.Errorf("AgentDefaults.DefaultSlingFormula = %q, want %q", cfg.AgentDefaults.DefaultSlingFormula, "mol-focus-review")
	}
	if got := cfg.AgentDefaults.AppendFragments; len(got) != 1 || got[0] != "command-glossary" {
		t.Errorf("AgentDefaults.AppendFragments = %v, want [command-glossary]", got)
	}
	if !reflect.DeepEqual(cfg.AgentsDefaults, AgentDefaults{}) {
		t.Errorf("AgentsDefaults = %#v, want zero value after normalization", cfg.AgentsDefaults)
	}
	found := false
	for _, a := range cfg.Agents {
		if a.Name == "mayor" {
			found = true
			if got := a.EffectiveDefaultSlingFormula(); got != "mol-focus-review" {
				t.Errorf("mayor EffectiveDefaultSlingFormula = %q, want %q", got, "mol-focus-review")
			}
		}
	}
	if !found {
		t.Fatal("agent 'mayor' not found")
	}
}

func TestLoadWithIncludesRejectsPackAuthoringSurfaces(t *testing.T) {
	tests := []struct {
		name     string
		packBody string
		want     string
	}{
		{
			name: "agents_alias",
			packBody: `
[agents]
append_fragments = ["footer"]
`,
			want: "[agents] is a city.toml compatibility alias for [agent_defaults], not a pack.toml field",
		},
		{
			name: "default_rig_imports",
			packBody: `
[defaults.rig.imports.ops]
source = "../ops"
`,
			want: "[defaults.rig.imports] belongs in city.toml, not pack.toml",
		},
		{
			name: "formulas_dir",
			packBody: `
[formulas]
dir = "legacy-formulas"
`,
			want: "[formulas].dir is no longer supported; use the well-known formulas/ directory",
		},
		{
			name: "rig_patches",
			packBody: `
[[patches.rigs]]
name = "app"
prefix = "ga"
`,
			want: "[[patches.rigs]] is only valid in city.toml; pack.toml supports [[patches.agent]] only",
		},
		{
			name: "provider_patches",
			packBody: `
[[patches.providers]]
name = "local"
command = "false"
`,
			want: "[[patches.providers]] is only valid in city.toml; pack.toml supports [[patches.agent]] only",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
`)
			fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "test"
schema = 2
` + tt.packBody)

			_, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err == nil {
				t.Fatal("expected LoadWithIncludes to reject pack authoring surface")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadWithIncludes_ConcatRigs(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["rigs/hw.toml"]

[workspace]
name = "test"

[[rigs]]
name = "project-a"
path = "/tmp/a"
`)
	fs.Files["/city/rigs/hw.toml"] = []byte(`
[[rigs]]
name = "hello-world"
path = "/tmp/hw"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if len(cfg.Rigs) != 2 {
		t.Fatalf("len(Rigs) = %d, want 2", len(cfg.Rigs))
	}
	if cfg.Rigs[0].Name != "project-a" {
		t.Errorf("Rigs[0].Name = %q, want %q", cfg.Rigs[0].Name, "project-a")
	}
	if cfg.Rigs[1].Name != "hello-world" {
		t.Errorf("Rigs[1].Name = %q, want %q", cfg.Rigs[1].Name, "hello-world")
	}
	if prov.Rigs["project-a"] != "/city/city.toml" {
		t.Errorf("project-a source = %q, want root", prov.Rigs["project-a"])
	}
	if prov.Rigs["hello-world"] != "/city/rigs/hw.toml" {
		t.Errorf("hello-world source = %q, want fragment", prov.Rigs["hello-world"])
	}
}

func TestLoadWithIncludes_MultipleFragments(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["a.toml", "b.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/a.toml"] = []byte(`
[[agent]]
name = "alpha"
`)
	fs.Files["/city/b.toml"] = []byte(`
[[agent]]
name = "beta"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 2 {
		t.Fatalf("len(explicit Agents) = %d, want 2", len(explicit))
	}
	if explicit[0].Name != "alpha" {
		t.Errorf("Agents[0].Name = %q, want %q", explicit[0].Name, "alpha")
	}
	if explicit[1].Name != "beta" {
		t.Errorf("Agents[1].Name = %q, want %q", explicit[1].Name, "beta")
	}
	if len(prov.Sources) != 3 {
		t.Errorf("len(Sources) = %d, want 3", len(prov.Sources))
	}
}

func TestLoadWithIncludes_WildcardPatchDeferredForImplicitAgents(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	writeFile("city.toml", `
[workspace]
name = "test"

[providers.claude]
base = "builtin:claude"

[providers.llama]
base = "builtin:claude"

[[rigs]]
name = "rig-a"
path = "."

[[rigs]]
name = "rig-b"
path = "."

[[patches.agent]]
name = "claude"
rig = "*"
provider = "llama"
`)
	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	matched := 0
	for _, a := range cfg.Agents {
		if a.Name != "claude" {
			continue
		}
		matched++
		if a.Provider != "llama" {
			t.Fatalf("agent %q provider = %q, want llama", a.QualifiedName(), a.Provider)
		}
	}
	if matched != 3 {
		t.Fatalf("matched = %d, want 3 implicit agents", matched)
	}
}

func TestLoadWithIncludes_WildcardPatchMixedExplicitAndImplicit(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	writeFile("city.toml", `
[workspace]
name = "test"

[providers.claude]
base = "builtin:claude"

[providers.custom]
base = "builtin:claude"

[[agent]]
name = "claude"
provider = "custom"

[[rigs]]
name = "rig-a"
path = "."

[[patches.agent]]
name = "claude"
rig = "*"
suspended = true
`)
	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	matched := 0
	for _, a := range cfg.Agents {
		if a.Name != "claude" {
			continue
		}
		matched++
		if !a.Suspended {
			t.Fatalf("agent %q should be suspended", a.QualifiedName())
		}
	}
	if matched != 2 {
		t.Fatalf("matched = %d, want 2", matched)
	}
}

func TestLoadWithIncludes_RecursiveIncludeFails(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["fragment.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/fragment.toml"] = []byte(`
include = ["other.toml"]

[[agent]]
name = "worker"
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected error for recursive includes")
	}
	if !strings.Contains(err.Error(), "not allowed in fragments") {
		t.Errorf("error = %q, want contains 'not allowed in fragments'", err)
	}
}

func TestLoadWithIncludes_FragmentNotFound(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["missing.toml"]

[workspace]
name = "test"
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected error for missing fragment")
	}
	if !strings.Contains(err.Error(), "missing.toml") {
		t.Errorf("error = %q, want mention of missing.toml", err)
	}
}

func TestLoadWithIncludes_FragmentParseError(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["bad.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/bad.toml"] = []byte(`{{invalid toml`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected parse error")
	}
	if !strings.Contains(err.Error(), "bad.toml") {
		t.Errorf("error = %q, want mention of bad.toml", err)
	}
}

func TestLoadWithIncludes_ProviderDeepMerge(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["override.toml"]

[workspace]
name = "test"

[providers.custom]
command = "my-agent"
prompt_mode = "arg"
ready_delay_ms = 5000
`)
	fs.Files["/city/override.toml"] = []byte(`
[providers.custom]
ready_delay_ms = 10000
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	p := cfg.Providers["custom"]
	// Unchanged fields preserved.
	if p.Command != "my-agent" {
		t.Errorf("Command = %q, want %q", p.Command, "my-agent")
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "arg")
	}
	// Overridden field.
	if p.ReadyDelayMs != 10000 {
		t.Errorf("ReadyDelayMs = %d, want 10000", p.ReadyDelayMs)
	}
	// Collision warning for ready_delay_ms.
	if len(prov.Warnings) != 1 {
		t.Fatalf("len(Warnings) = %d, want 1: %v", len(prov.Warnings), prov.Warnings)
	}
	if !strings.Contains(prov.Warnings[0], "ready_delay_ms") {
		t.Errorf("warning = %q, want mention of ready_delay_ms", prov.Warnings[0])
	}
}

func TestLoadWithIncludes_ProviderAddsNew(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["providers.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/providers.toml"] = []byte(`
[providers.custom]
command = "my-agent"
prompt_mode = "flag"
prompt_flag = "--prompt"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	p, ok := cfg.Providers["custom"]
	if !ok {
		t.Fatal("provider 'custom' not found")
	}
	if p.Command != "my-agent" {
		t.Errorf("Command = %q, want %q", p.Command, "my-agent")
	}
	if p.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want %q", p.PromptFlag, "--prompt")
	}
	// No collision warnings for new provider.
	if len(prov.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_ProviderEnvMerge(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["env.toml"]

[workspace]
name = "test"

[providers.custom]
command = "agent"

[providers.custom.env]
KEY_A = "1"
KEY_B = "2"
`)
	fs.Files["/city/env.toml"] = []byte(`
[providers.custom.env]
KEY_B = "override"
KEY_C = "3"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	env := cfg.Providers["custom"].Env
	if env["KEY_A"] != "1" {
		t.Errorf("KEY_A = %q, want %q", env["KEY_A"], "1")
	}
	if env["KEY_B"] != "override" {
		t.Errorf("KEY_B = %q, want %q", env["KEY_B"], "override")
	}
	if env["KEY_C"] != "3" {
		t.Errorf("KEY_C = %q, want %q", env["KEY_C"], "3")
	}
	// KEY_B collision warning.
	found := false
	for _, w := range prov.Warnings {
		if strings.Contains(w, "KEY_B") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected warning about KEY_B collision, got: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_FragmentUpstreamComposes(t *testing.T) {
	// A [upstreams.<name>] block declared in a city fragment must compose into
	// the city's Upstreams map; without it, a valid layered city silently loses
	// the upstream declaration and later session resolution fails with
	// "not declared".
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["upstreams.toml"]

[workspace]
name = "test"

[upstreams.base_only]
base_url = "https://base.example"

[upstreams.shared]
base_url = "https://city.example"
`)
	fs.Files["/city/upstreams.toml"] = []byte(`
[upstreams.frag_only]
base_url = "https://frag.example"

[upstreams.shared]
base_url = "https://fragment-override.example"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Base-only upstream preserved.
	if got := cfg.Upstreams["base_only"].BaseURL; got != "https://base.example" {
		t.Errorf("base_only.BaseURL = %q, want %q", got, "https://base.example")
	}
	// Fragment-declared upstream composed in (the finding: it must not be dropped).
	if got := cfg.Upstreams["frag_only"].BaseURL; got != "https://frag.example" {
		t.Errorf("frag_only.BaseURL = %q, want %q", got, "https://frag.example")
	}
	// Collision: the included fragment replaces the base entry and warns,
	// matching provider/pack merge behavior.
	if got := cfg.Upstreams["shared"].BaseURL; got != "https://fragment-override.example" {
		t.Errorf("shared.BaseURL = %q, want fragment override", got)
	}
	found := false
	for _, w := range prov.Warnings {
		if strings.Contains(w, "shared") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected collision warning for upstream %q, got: %v", "shared", prov.Warnings)
	}
}

func TestLoadWithIncludes_ProviderUpstreamEnvMerge(t *testing.T) {
	// A fragment override of a provider's [providers.<name>.upstream_env]
	// serving-env binding must deep-merge per sub-field: untouched names survive,
	// defined names override (with a collision warning), new names are added.
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["binding.toml"]

[workspace]
name = "test"

[providers.custom]
command = "agent"

[providers.custom.upstream_env]
base_url = "BASE_A"
api_key = "KEY_A"
`)
	fs.Files["/city/binding.toml"] = []byte(`
[providers.custom.upstream_env]
api_key = "KEY_OVERRIDE"
auth_token = "TOKEN_B"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	b := cfg.Providers["custom"].UpstreamEnv
	// Untouched sub-field preserved.
	if b.BaseURL != "BASE_A" {
		t.Errorf("BaseURL = %q, want %q", b.BaseURL, "BASE_A")
	}
	// Overridden sub-field.
	if b.APIKey != "KEY_OVERRIDE" {
		t.Errorf("APIKey = %q, want %q", b.APIKey, "KEY_OVERRIDE")
	}
	// New sub-field added from the fragment.
	if b.AuthToken != "TOKEN_B" {
		t.Errorf("AuthToken = %q, want %q", b.AuthToken, "TOKEN_B")
	}
	// Collision warning for the overridden api_key binding.
	found := false
	for _, w := range prov.Warnings {
		if strings.Contains(w, "upstream_env.api_key") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected api_key collision warning, got: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_WorkspaceMerge(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["ws.toml"]

[workspace]
name = "bright-lights"
provider = "claude"

[providers.claude]
base = "builtin:claude"

[providers.gemini]
base = "builtin:gemini"
`)
	fs.Files["/city/ws.toml"] = []byte(`
[workspace]
provider = "gemini"
session_template = "custom-{{.Agent}}"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Name unchanged (fragment didn't define it).
	if cfg.Workspace.Name != "bright-lights" {
		t.Errorf("Name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	// Provider overridden.
	if cfg.Workspace.Provider != "gemini" {
		t.Errorf("Provider = %q, want %q", cfg.Workspace.Provider, "gemini")
	}
	// SessionTemplate added from fragment.
	if cfg.Workspace.SessionTemplate != "custom-{{.Agent}}" {
		t.Errorf("SessionTemplate = %q, want %q", cfg.Workspace.SessionTemplate, "custom-{{.Agent}}")
	}
	// Provenance tracking.
	if prov.Workspace["name"] != "/city/city.toml" {
		t.Errorf("name source = %q, want root", prov.Workspace["name"])
	}
	if prov.Workspace["provider"] != "/city/ws.toml" {
		t.Errorf("provider source = %q, want fragment", prov.Workspace["provider"])
	}
	// Collision warning for provider.
	found := false
	for _, w := range prov.Warnings {
		if strings.Contains(w, "workspace.provider") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected warning about workspace.provider collision, got: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_PromptTemplatePathAdjustment(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["agents/team.toml"]

[workspace]
name = "test"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`)
	fs.Files["/city/agents/team.toml"] = []byte(`
[[agent]]
name = "worker"
dir = "project"
prompt_template = "prompts/worker.md"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Root agent's path unchanged (already city-root-relative).
	if cfg.Agents[0].PromptTemplate != "prompts/mayor.md" {
		t.Errorf("mayor prompt_template = %q, want %q",
			cfg.Agents[0].PromptTemplate, "prompts/mayor.md")
	}
	// Fragment agent's path adjusted to city-root-relative.
	// "prompts/worker.md" relative to /city/agents/ → "agents/prompts/worker.md"
	want := "agents/prompts/worker.md"
	if cfg.Agents[1].PromptTemplate != want {
		t.Errorf("worker prompt_template = %q, want %q",
			cfg.Agents[1].PromptTemplate, want)
	}
}

func TestLoadWithIncludes_CityRootPath(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["agents/team.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/agents/team.toml"] = []byte(`
[[agent]]
name = "worker"
prompt_template = "//prompts/worker.md"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// "//" prefix resolves to city root.
	if cfg.Agents[0].PromptTemplate != "prompts/worker.md" {
		t.Errorf("prompt_template = %q, want %q",
			cfg.Agents[0].PromptTemplate, "prompts/worker.md")
	}
}

func TestLoadWithIncludes_IncludePreserved(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["a.toml"]

[workspace]
name = "test"
`)
	fs.Files["/city/a.toml"] = []byte(`
[[agent]]
name = "worker"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Include must be preserved so Marshal() round-trips city.toml correctly.
	if len(cfg.Include) != 1 || cfg.Include[0] != "a.toml" {
		t.Errorf("Include = %v, want [a.toml]", cfg.Include)
	}
}

func TestLoadWithIncludes_SimpleSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[beads]
provider = "bd"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[beads]
provider = "file"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Beads.Provider != "file" {
		t.Errorf("Beads.Provider = %q, want %q", cfg.Beads.Provider, "file")
	}
}

func TestLoadWithIncludes_UsageSectionFromFragment(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"
`)
	// The root city does not configure [usage]; an imported fragment does. The
	// composed config must honor the fragment's sink, not silently fall back to
	// the default local sink (gastownhall/gascity#3513 review).
	fs.Files["/city/infra.toml"] = []byte(`
[usage]
provider = "discard"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Usage.Provider != "discard" {
		t.Errorf("Usage.Provider = %q, want %q (imported [usage] fragment must compose)", cfg.Usage.Provider, "discard")
	}
}

func TestResolveConfigPath(t *testing.T) {
	tests := []struct {
		name     string
		p        string
		declDir  string
		cityRoot string
		want     string
	}{
		{"relative", "agents/mayor.toml", "/city", "/city", "/city/agents/mayor.toml"},
		{"absolute", "/etc/config.toml", "/city", "/city", "/etc/config.toml"},
		{"city-root", "//prompts/mayor.md", "/city/agents", "/city", "/city/prompts/mayor.md"},
		{"nested-relative", "sub/file.toml", "/city/agents", "/city", "/city/agents/sub/file.toml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveConfigPath(tt.p, tt.declDir, tt.cityRoot)
			if got != tt.want {
				t.Errorf("resolveConfigPath(%q, %q, %q) = %q, want %q",
					tt.p, tt.declDir, tt.cityRoot, got, tt.want)
			}
		})
	}
}

func TestAdjustFragmentPath(t *testing.T) {
	tests := []struct {
		name     string
		p        string
		fragDir  string
		cityRoot string
		want     string
	}{
		{"empty", "", "/city/agents", "/city", ""},
		{"absolute", "/abs/path.md", "/city/agents", "/city", "/abs/path.md"},
		{"city-root", "//prompts/foo.md", "/city/agents", "/city", "prompts/foo.md"},
		{"relative", "prompts/foo.md", "/city/agents", "/city", "agents/prompts/foo.md"},
		{"same-dir", "foo.md", "/city", "/city", "foo.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := adjustFragmentPath(tt.p, tt.fragDir, tt.cityRoot)
			if got != tt.want {
				t.Errorf("adjustFragmentPath(%q, %q, %q) = %q, want %q",
					tt.p, tt.fragDir, tt.cityRoot, got, tt.want)
			}
		})
	}
}

func TestLoadWithIncludes_WorkspaceProvenanceTracking(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
provider = "claude"

[providers.claude]
base = "builtin:claude"
`)
	_, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if prov.Workspace["name"] != "/city/city.toml" {
		t.Errorf("name source = %q, want root", prov.Workspace["name"])
	}
	if prov.Workspace["provider"] != "/city/city.toml" {
		t.Errorf("provider source = %q, want root", prov.Workspace["provider"])
	}
	// session_template not defined → not in provenance.
	if _, ok := prov.Workspace["session_template"]; ok {
		t.Error("session_template should not be in provenance (not defined)")
	}
}

func TestLoadWithIncludes_MergePacks(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["remote.toml"]

[workspace]
name = "test"

[packs.gastown]
source = "https://github.com/example/gastown"
ref = "v1.0.0"
`)
	fs.Files["/city/remote.toml"] = []byte(`
[packs.ralph]
source = "https://github.com/example/ralph"
ref = "main"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if len(cfg.Packs) != 2 {
		t.Fatalf("len(Packs) = %d, want 2", len(cfg.Packs))
	}
	if cfg.Packs["gastown"].Source != "https://github.com/example/gastown" {
		t.Errorf("gastown source = %q", cfg.Packs["gastown"].Source)
	}
	if cfg.Packs["ralph"].Source != "https://github.com/example/ralph" {
		t.Errorf("ralph source = %q", cfg.Packs["ralph"].Source)
	}
	if other := warningsExcludingV1Surfaces(prov.Warnings); len(other) != 0 {
		t.Errorf("unexpected non-v1-surface warnings: %v", other)
	}
}

func TestLoadWithIncludes_MergePacks_Collision(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["override.toml"]

[workspace]
name = "test"

[packs.gastown]
source = "https://github.com/example/gastown"
ref = "v1.0.0"
`)
	fs.Files["/city/override.toml"] = []byte(`
[packs.gastown]
source = "https://github.com/other/gastown"
ref = "v2.0.0"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Last writer wins.
	if cfg.Packs["gastown"].Ref != "v2.0.0" {
		t.Errorf("gastown ref = %q, want v2.0.0", cfg.Packs["gastown"].Ref)
	}
	// Collision warning.
	found := false
	for _, w := range prov.Warnings {
		if strings.Contains(w, "gastown") && strings.Contains(w, "redefined") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected collision warning for gastown, got: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_WorkspaceInstallAgentHooksMerge(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["frag.toml"]

[workspace]
name = "test"
install_agent_hooks = ["claude"]
`)
	fs.Files["/city/frag.toml"] = []byte(`
[workspace]
install_agent_hooks = ["gemini", "copilot"]
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Fragment replaces root.
	got := cfg.Workspace.InstallAgentHooks
	if len(got) != 2 || got[0] != "gemini" || got[1] != "copilot" {
		t.Errorf("InstallAgentHooks = %v, want [gemini copilot]", got)
	}
	// Provenance tracks the override.
	if prov.Workspace["install_agent_hooks"] != "/city/frag.toml" {
		t.Errorf("provenance = %q, want frag.toml", prov.Workspace["install_agent_hooks"])
	}
	// Should produce a collision warning.
	foundWarning := false
	for _, w := range prov.Warnings {
		if w == `workspace.install_agent_hooks redefined by "/city/frag.toml"` {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Errorf("expected collision warning, got: %v", prov.Warnings)
	}
}

func TestLoadWithIncludes_WorkspaceInstallAgentHooksProvenance(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
install_agent_hooks = ["claude"]
`)
	_, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if prov.Workspace["install_agent_hooks"] != "/city/city.toml" {
		t.Errorf("provenance = %q, want root", prov.Workspace["install_agent_hooks"])
	}
}

func TestAdjustAgentPaths_SourceDirSet(t *testing.T) {
	agents := []Agent{
		{Name: "worker", PromptTemplate: "prompts/worker.md"},
		{Name: "boss"},
	}
	adjustAgentPaths(agents, "/city/fragments", "/city")

	// Both agents should get SourceDir set to fragment dir.
	for _, a := range agents {
		if a.SourceDir != "/city/fragments" {
			t.Errorf("agent %q: SourceDir = %q, want /city/fragments", a.Name, a.SourceDir)
		}
	}
}

func TestAdjustAgentPaths_SessionSetupScriptPreserved(t *testing.T) {
	agents := []Agent{
		{Name: "worker", SessionSetupScript: "scripts/setup.sh"},
		{Name: "boss", SessionSetupScript: "//scripts/global.sh"},
		{Name: "plain"},
	}
	adjustAgentPaths(agents, "/city/fragments", "/city")

	// Relative path: preserved for runtime SourceDir-based resolution.
	if agents[0].SessionSetupScript != "scripts/setup.sh" {
		t.Errorf("worker script = %q, want scripts/setup.sh", agents[0].SessionSetupScript)
	}
	// "//" path: preserved so runtime can resolve explicitly against city root.
	if agents[1].SessionSetupScript != "//scripts/global.sh" {
		t.Errorf("boss script = %q, want //scripts/global.sh", agents[1].SessionSetupScript)
	}
	// Empty: unchanged.
	if agents[2].SessionSetupScript != "" {
		t.Errorf("plain script = %q, want empty", agents[2].SessionSetupScript)
	}
}

func TestLoadWithIncludes_FragmentPatchSessionSetupScriptResolvedFromFragmentDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
include = ["fragments/patch.toml"]

[workspace]
name = "test"
includes = ["packs/base"]
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	writeFile("fragments/patch.toml", `
[[patches.agent]]
name = "worker"
session_setup_script = "scripts/theme.sh"
`)
	writeFile("fragments/scripts/theme.sh", "#!/bin/sh\necho themed\n")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(agents))
	}
	want := filepath.Join(dir, "fragments/scripts/theme.sh")
	if agents[0].SessionSetupScript != want {
		t.Fatalf("SessionSetupScript = %q, want %q", agents[0].SessionSetupScript, want)
	}
}

func TestLoadWithIncludes_FragmentPatchPromptTemplateAndOverlayDirResolvedFromFragmentDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
include = ["fragments/patch.toml"]

[workspace]
name = "test"
includes = ["packs/base"]
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	writeFile("fragments/patch.toml", `
[[patches.agent]]
name = "worker"
prompt_template = "prompts/theme.md"
overlay_dir = "overlays/theme"
`)
	writeFile("fragments/prompts/theme.md", "fragment prompt\n")
	writeFile("fragments/overlays/theme/.keep", "")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit agents) = %d, want 1", len(agents))
	}
	if agents[0].PromptTemplate != "fragments/prompts/theme.md" {
		t.Fatalf("PromptTemplate = %q, want fragments/prompts/theme.md", agents[0].PromptTemplate)
	}
	if agents[0].OverlayDir != "fragments/overlays/theme" {
		t.Fatalf("OverlayDir = %q, want fragments/overlays/theme", agents[0].OverlayDir)
	}
}

func TestLoadWithIncludes_RootPatchSessionSetupScriptResolvedFromCityDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
[workspace]
name = "test"
includes = ["packs/base"]

[[patches.agent]]
name = "worker"
session_setup_script = "scripts/local.sh"
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	writeFile("scripts/local.sh", "#!/bin/sh\necho local\n")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(agents))
	}
	want := filepath.Join(dir, "scripts/local.sh")
	if agents[0].SessionSetupScript != want {
		t.Fatalf("SessionSetupScript = %q, want %q", agents[0].SessionSetupScript, want)
	}
}

func TestLoadWithIncludes_RootPatchPromptTemplateAndOverlayDirResolvedFromCityDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
[workspace]
name = "test"
includes = ["packs/base"]

[[patches.agent]]
name = "worker"
prompt_template = "prompts/local.md"
overlay_dir = "overlays/local"
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "city"
`)
	writeFile("prompts/local.md", "city prompt\n")
	writeFile("overlays/local/.keep", "")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit agents) = %d, want 1", len(agents))
	}
	if agents[0].PromptTemplate != "prompts/local.md" {
		t.Fatalf("PromptTemplate = %q, want prompts/local.md", agents[0].PromptTemplate)
	}
	if agents[0].OverlayDir != "overlays/local" {
		t.Fatalf("OverlayDir = %q, want overlays/local", agents[0].OverlayDir)
	}
}

func TestLoadWithIncludes_FragmentRigOverridePromptTemplateAndOverlayDirApplyEndToEnd(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
include = ["fragments/rig.toml"]

[workspace]
name = "test"
`)
	writeFile("fragments/rig.toml", `
[[rigs]]
name = "hw"
path = "rig"
includes = ["packs/base"]

  [[rigs.overrides]]
  agent = "worker"
  prompt_template = "prompts/rig-worker.md"
  overlay_dir = "overlays/rig-worker"
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "rig"
prompt_template = "prompts/base-worker.md"
overlay_dir = "overlays/base-worker"
`)
	writeFile("fragments/prompts/rig-worker.md", "rig override prompt\n")
	writeFile("fragments/overlays/rig-worker/.keep", "")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit agents) = %d, want 1", len(agents))
	}
	if agents[0].PromptTemplate != "fragments/prompts/rig-worker.md" {
		t.Fatalf("PromptTemplate = %q, want fragments/prompts/rig-worker.md", agents[0].PromptTemplate)
	}
	if agents[0].OverlayDir != "fragments/overlays/rig-worker" {
		t.Fatalf("OverlayDir = %q, want fragments/overlays/rig-worker", agents[0].OverlayDir)
	}
}

func TestLoadWithIncludes_RootRigOverrideSessionSetupScriptResolvedFromCityDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
[workspace]
name = "test"

[[rigs]]
name = "hw"
path = "rig"
includes = ["packs/base"]

  [[rigs.overrides]]
  agent = "worker"
  session_setup_script = "scripts/rig-local.sh"
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "rig"
`)
	writeFile("scripts/rig-local.sh", "#!/bin/sh\necho city-override\n")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(agents))
	}
	want := filepath.Join(dir, "scripts/rig-local.sh")
	if agents[0].SessionSetupScript != want {
		t.Fatalf("SessionSetupScript = %q, want %q", agents[0].SessionSetupScript, want)
	}
}

func TestLoadWithIncludes_FragmentRigOverrideSessionSetupScriptResolvedFromFragmentDir(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, data string) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	writeFile("city.toml", `
include = ["fragments/rig.toml"]

[workspace]
name = "test"
`)
	writeFile("fragments/rig.toml", `
[[rigs]]
name = "hw"
path = "rig"
includes = ["packs/base"]

  [[rigs.overrides]]
  agent = "worker"
  session_setup_script = "scripts/fragment-local.sh"
`)
	writeFile("packs/base/pack.toml", `
[pack]
name = "base"
schema = 1

[[agent]]
name = "worker"
scope = "rig"
`)
	writeFile("fragments/scripts/fragment-local.sh", "#!/bin/sh\necho fragment-override\n")

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	agents := explicitAgents(cfg.Agents)
	if len(agents) != 1 {
		t.Fatalf("len(explicit Agents) = %d, want 1", len(agents))
	}
	want := filepath.Join(dir, "fragments/scripts/fragment-local.sh")
	if agents[0].SessionSetupScript != want {
		t.Fatalf("SessionSetupScript = %q, want %q", agents[0].SessionSetupScript, want)
	}
}

func TestAdjustAgentPaths_OverlayDirAdjusted(t *testing.T) {
	agents := []Agent{
		{Name: "worker", OverlayDir: "overlays/worker"},
		{Name: "boss", OverlayDir: "//overlays/global"},
		{Name: "plain"},
	}
	adjustAgentPaths(agents, "/city/fragments", "/city")

	// Relative path: resolved fragment-relative → city-root-relative.
	if agents[0].OverlayDir != "fragments/overlays/worker" {
		t.Errorf("worker overlay = %q, want fragments/overlays/worker", agents[0].OverlayDir)
	}
	// "//" path: resolved to city root.
	if agents[1].OverlayDir != "overlays/global" {
		t.Errorf("boss overlay = %q, want overlays/global", agents[1].OverlayDir)
	}
	// Empty: unchanged.
	if agents[2].OverlayDir != "" {
		t.Errorf("plain overlay = %q, want empty", agents[2].OverlayDir)
	}
}

func TestAdjustAgentOverridePaths_AllFields(t *testing.T) {
	promptRel := "prompts/custom.md"
	overlayRel := "overlays/custom"
	scriptRel := "scripts/setup.sh"
	promptAbs := "/abs/prompt.md"
	overlayAbs := "/abs/overlay"
	scriptAbs := "/abs/setup.sh"
	promptCity := "//prompts/global.md"
	overlayCity := "//overlays/global"

	overrides := []AgentOverride{
		// Relative paths should be adjusted.
		{Agent: "worker", PromptTemplate: &promptRel, OverlayDir: &overlayRel, SessionSetupScript: &scriptRel},
		// Absolute paths pass through unchanged.
		{Agent: "abs", PromptTemplate: &promptAbs, OverlayDir: &overlayAbs, SessionSetupScript: &scriptAbs},
		// "//" paths resolve to city root.
		{Agent: "city", PromptTemplate: &promptCity, OverlayDir: &overlayCity},
		// Nil fields: unchanged.
		{Agent: "empty"},
	}
	adjustAgentOverridePaths(overrides, "/city/packs/mypack", "/city")

	// Relative paths: prompt_template/overlay_dir → city-root-relative via adjustFragmentPath.
	if *overrides[0].PromptTemplate != "packs/mypack/prompts/custom.md" {
		t.Errorf("worker prompt = %q, want packs/mypack/prompts/custom.md", *overrides[0].PromptTemplate)
	}
	if *overrides[0].OverlayDir != "packs/mypack/overlays/custom" {
		t.Errorf("worker overlay = %q, want packs/mypack/overlays/custom", *overrides[0].OverlayDir)
	}
	// session_setup_script → absolute via resolveConfigPath.
	if *overrides[0].SessionSetupScript != "/city/packs/mypack/scripts/setup.sh" {
		t.Errorf("worker script = %q, want /city/packs/mypack/scripts/setup.sh", *overrides[0].SessionSetupScript)
	}

	// Absolute paths unchanged.
	if *overrides[1].PromptTemplate != "/abs/prompt.md" {
		t.Errorf("abs prompt = %q, want /abs/prompt.md", *overrides[1].PromptTemplate)
	}
	if *overrides[1].OverlayDir != "/abs/overlay" {
		t.Errorf("abs overlay = %q, want /abs/overlay", *overrides[1].OverlayDir)
	}

	// "//" paths resolve to city root.
	if *overrides[2].PromptTemplate != "prompts/global.md" {
		t.Errorf("city prompt = %q, want prompts/global.md", *overrides[2].PromptTemplate)
	}
	if *overrides[2].OverlayDir != "overlays/global" {
		t.Errorf("city overlay = %q, want overlays/global", *overrides[2].OverlayDir)
	}

	// Nil fields stay nil.
	if overrides[3].PromptTemplate != nil {
		t.Errorf("empty prompt = %v, want nil", overrides[3].PromptTemplate)
	}
	if overrides[3].OverlayDir != nil {
		t.Errorf("empty overlay = %v, want nil", overrides[3].OverlayDir)
	}
}

func TestLoadWithIncludes_MultipleCityPacks(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/packs/alpha/pack.toml"] = []byte(`
[pack]
name = "alpha"
schema = 1

[[agent]]
name = "agent-a"
`)
	fs.Files["/city/packs/beta/pack.toml"] = []byte(`
[pack]
name = "beta"
schema = 1

[[agent]]
name = "agent-b"
`)
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
includes = ["packs/alpha", "packs/beta"]

[[agent]]
name = "existing"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Should have 3 explicit agents: agent-a, agent-b (from packs), then existing.
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 3 {
		t.Fatalf("got %d explicit agents, want 3", len(explicit))
	}
	if explicit[0].Name != "agent-a" {
		t.Errorf("first agent = %q, want agent-a", explicit[0].Name)
	}
	if explicit[1].Name != "agent-b" {
		t.Errorf("second agent = %q, want agent-b", explicit[1].Name)
	}
	if explicit[2].Name != "existing" {
		t.Errorf("third agent = %q, want existing", explicit[2].Name)
	}

	// Provenance should track city pack agents.
	if _, ok := prov.Agents["agent-a"]; !ok {
		t.Error("provenance should track agent-a")
	}
	if _, ok := prov.Agents["agent-b"]; !ok {
		t.Error("provenance should track agent-b")
	}
}

func TestLoadWithIncludes_MultipleRigPacks(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/packs/alpha/pack.toml"] = []byte(`
[pack]
name = "alpha"
schema = 1

[[agent]]
name = "worker-a"
`)
	fs.Files["/city/packs/beta/pack.toml"] = []byte(`
[pack]
name = "beta"
schema = 1

[[agent]]
name = "worker-b"
`)
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "mayor"

[[rigs]]
name = "hw"
path = "/home/user/hw"
includes = ["packs/alpha", "packs/beta"]
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Should have 3 explicit agents: mayor, then worker-a and worker-b from rig packs.
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 3 {
		t.Fatalf("got %d explicit agents, want 3", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("first agent = %q, want mayor", explicit[0].Name)
	}
	if explicit[1].Name != "worker-a" || explicit[1].Dir != "hw" {
		t.Errorf("second agent: name=%q dir=%q, want worker-a/hw", explicit[1].Name, explicit[1].Dir)
	}
	if explicit[2].Name != "worker-b" || explicit[2].Dir != "hw" {
		t.Errorf("third agent: name=%q dir=%q, want worker-b/hw", explicit[2].Name, explicit[2].Dir)
	}

	// Provenance should track rig pack agents.
	if _, ok := prov.Agents["hw/worker-a"]; !ok {
		t.Error("provenance should track hw/worker-a")
	}
	if _, ok := prov.Agents["hw/worker-b"]; !ok {
		t.Error("provenance should track hw/worker-b")
	}
}

func TestLoadWithIncludes_BothSingularAndPluralPacks(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/packs/singular/pack.toml"] = []byte(`
[pack]
name = "singular"
schema = 1

[[agent]]
name = "from-singular"
`)
	fs.Files["/city/packs/plural/pack.toml"] = []byte(`
[pack]
name = "plural"
schema = 1

[[agent]]
name = "from-plural"
`)
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
includes = ["packs/singular", "packs/plural"]
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Should have 2 explicit agents: from-singular first, then from-plural.
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 2 {
		t.Fatalf("got %d explicit agents, want 2", len(explicit))
	}
	if explicit[0].Name != "from-singular" {
		t.Errorf("first agent = %q, want from-singular", explicit[0].Name)
	}
	if explicit[1].Name != "from-plural" {
		t.Errorf("second agent = %q, want from-plural", explicit[1].Name)
	}
}

func TestLoadWithIncludes_SessionSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[session]
provider = "subprocess"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[session]
provider = "fake"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Session.Provider != "fake" {
		t.Errorf("Session.Provider = %q, want %q", cfg.Session.Provider, "fake")
	}
}

func TestLoadWithIncludes_SessionSleepMergesPerField(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[session_sleep]
interactive_resume = "60s"
interactive_fresh = "off"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[session_sleep]
noninteractive = "0s"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.SessionSleep.InteractiveResume != "60s" {
		t.Fatalf("InteractiveResume = %q, want 60s", cfg.SessionSleep.InteractiveResume)
	}
	if cfg.SessionSleep.InteractiveFresh != SessionSleepOff {
		t.Fatalf("InteractiveFresh = %q, want %q", cfg.SessionSleep.InteractiveFresh, SessionSleepOff)
	}
	if cfg.SessionSleep.NonInteractive != "0s" {
		t.Fatalf("NonInteractive = %q, want 0s", cfg.SessionSleep.NonInteractive)
	}
}

func TestLoadWithIncludes_MailSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[mail]
provider = "fake"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[mail]
provider = "exec:/usr/local/bin/mail-bridge"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Mail.Provider != "exec:/usr/local/bin/mail-bridge" {
		t.Errorf("Mail.Provider = %q, want %q", cfg.Mail.Provider, "exec:/usr/local/bin/mail-bridge")
	}
}

func TestLoadWithIncludes_EventsSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[events]
provider = "fake"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[events]
provider = "exec:/usr/local/bin/events-bridge"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Events.Provider != "exec:/usr/local/bin/events-bridge" {
		t.Errorf("Events.Provider = %q, want %q", cfg.Events.Provider, "exec:/usr/local/bin/events-bridge")
	}
}

// TestLoadWithIncludes_EventsFragmentMergesPerKey pins that a fragment's
// [events] replaces only the keys it defines: a fragment that sets only
// [events.mirror] keeps the root's provider and [events.rotation] (rotation
// does not silently turn back on), and one that sets only [events.rotation]
// keeps the root's mirror. Every EventsConfig key needs a case here, and a
// merge line in mergeFragment.
func TestLoadWithIncludes_EventsFragmentMergesPerKey(t *testing.T) {
	const root = `
include = ["fragment.toml"]

[workspace]
name = "test"

[events]
provider = "fake"

[events.rotation]
enabled = false
archive_retain_age = "720h"

[events.mirror]
path = "/var/log/gascity/root/events.jsonl"
mode = "0600"
`
	fragments := map[string]string{
		"provider": "[events]\nprovider = \"exec:/usr/local/bin/events-bridge\"\n",
		"rotation": "[events.rotation]\nmax_size_bytes = 1024\n",
		"mirror":   "[events.mirror]\npath = \"/var/log/gascity/fragment/events.jsonl\"\n",
	}
	rootCfg, err := Parse([]byte(root))
	if err != nil {
		t.Fatalf("Parse(root): %v", err)
	}
	typ := reflect.TypeOf(EventsConfig{})
	keyOf := func(i int) string { return strings.Split(typ.Field(i).Tag.Get("toml"), ",")[0] }
	for i := 0; i < typ.NumField(); i++ {
		if _, ok := fragments[keyOf(i)]; !ok {
			t.Fatalf("events.%s has no fragment case: add one, and its merge line in mergeFragment", keyOf(i))
		}
		if reflect.ValueOf(rootCfg.Events).Field(i).IsZero() {
			t.Fatalf("the root leaves events.%s unset, so keeping it would look like dropping it", keyOf(i))
		}
	}
	for key, fragment := range fragments {
		t.Run(key, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(root)
			fs.Files["/city/fragment.toml"] = []byte(fragment)
			cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			fragCfg, err := Parse([]byte(fragment))
			if err != nil {
				t.Fatalf("Parse(fragment): %v", err)
			}
			got := reflect.ValueOf(cfg.Events)
			for i := 0; i < typ.NumField(); i++ {
				want := reflect.ValueOf(rootCfg.Events).Field(i)
				if keyOf(i) == key {
					want = reflect.ValueOf(fragCfg.Events).Field(i)
				}
				if !reflect.DeepEqual(got.Field(i).Interface(), want.Interface()) {
					t.Errorf("events.%s = %+v, want %+v", keyOf(i), got.Field(i).Interface(), want.Interface())
				}
			}
		})
	}
}

func TestLoadWithIncludes_OrdersSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[orders]
max_timeout = "30s"
`)
	fs.Files["/city/infra.toml"] = []byte(`
[orders]
max_timeout = "120s"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Orders.MaxTimeout != "120s" {
		t.Errorf("Orders.MaxTimeout = %q, want %q", cfg.Orders.MaxTimeout, "120s")
	}
}

func TestLoadWithIncludes_APISectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[api]
port = 8080
`)
	fs.Files["/city/infra.toml"] = []byte(`
[api]
port = 9090
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.API.Port != 9090 {
		t.Errorf("API.Port = %d, want %d", cfg.API.Port, 9090)
	}
}

func TestLoadWithIncludes_ConvergenceSectionOverride(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["infra.toml"]

[workspace]
name = "test"

[convergence]
max_per_agent = 2
max_total = 10
`)
	fs.Files["/city/infra.toml"] = []byte(`
[convergence]
max_per_agent = 5
max_total = 20
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.Convergence.MaxPerAgent != 5 {
		t.Errorf("Convergence.MaxPerAgent = %d, want %d", cfg.Convergence.MaxPerAgent, 5)
	}
	if cfg.Convergence.MaxTotal != 20 {
		t.Errorf("Convergence.MaxTotal = %d, want %d", cfg.Convergence.MaxTotal, 20)
	}
}

// initBareRepoWithFragment creates a bare git repo containing a TOML config
// fragment file. Returns the bare repo path.
func initBareRepoWithFragment(t *testing.T, fragmentPath, content string) string {
	t.Helper()
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	bareDir := filepath.Join(dir, "fragments.git")

	mustGit(t, "", "init", workDir)

	fragFile := filepath.Join(workDir, fragmentPath)
	if err := os.MkdirAll(filepath.Dir(fragFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fragFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, workDir, "add", "-A")
	mustGit(t, workDir, "commit", "-m", "add fragment")
	mustGit(t, workDir, "clone", "--bare", workDir, bareDir)

	return bareDir
}

func TestLoadWithIncludes_RemoteInclude(t *testing.T) {
	// Create a bare git repo with a TOML fragment.
	fragment := `
[[agent]]
name = "reviewer"
`
	bare := initBareRepoWithFragment(t, "agents.toml", fragment)

	// Set up a city that includes the remote repo.
	cityDir := t.TempDir()
	gcDir := filepath.Join(cityDir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Use file:// protocol to reference the bare repo with //subpath.
	remoteInclude := "file://" + bare + "//agents.toml"
	cacheName := includeCacheName("file://" + bare)
	cacheDir := filepath.Join(cityDir, ".gc", "cache", "includes", cacheName)
	if err := clonePack(bare, cacheDir, ""); err != nil {
		t.Fatalf("pre-clone cached include: %v", err)
	}

	cityToml := `
include = ["` + remoteInclude + `"]

[workspace]
name = "test-remote"

[[agent]]
name = "mayor"
`
	cityTomlPath := filepath.Join(cityDir, "city.toml")
	if err := os.WriteFile(cityTomlPath, []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, cityTomlPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes with remote include: %v", err)
	}

	// Root agent + remote fragment agent.
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 2 {
		t.Fatalf("len(explicit Agents) = %d, want 2", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("Agents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if explicit[1].Name != "reviewer" {
		t.Errorf("Agents[1].Name = %q, want %q", explicit[1].Name, "reviewer")
	}
}

func TestLoadWithIncludes_RemoteIncludeError(t *testing.T) {
	// A bogus remote URL should produce a clear error, not panic.
	cityDir := t.TempDir()
	gcDir := filepath.Join(cityDir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cityToml := `
include = ["https://example.com/nonexistent.git//agents.toml"]

[workspace]
name = "test-fail"
`
	cityTomlPath := filepath.Join(cityDir, "city.toml")
	if err := os.WriteFile(cityTomlPath, []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err := LoadWithIncludes(fsys.OSFS{}, cityTomlPath)
	if err == nil {
		t.Fatal("expected error for bogus remote include, got nil")
	}
	if !strings.Contains(err.Error(), "resolving include") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "resolving include")
	}

	cacheDir := filepath.Join(cityDir, ".gc", "cache", "includes", includeCacheName("https://example.com/nonexistent.git"))
	if _, statErr := os.Stat(cacheDir); !os.IsNotExist(statErr) {
		t.Errorf("cache dir %q should not have been created; stat err = %v", cacheDir, statErr)
	}
}

func TestLoadWithIncludes_PackGlobal(t *testing.T) {
	dir := t.TempDir()

	// Create a pack with [global] section and one agent.
	writeFile(t, dir, "packs/ui/pack.toml", `
[pack]
name = "ui-theme"
schema = 1

[global]
session_live = [
    "{{.ConfigDir}}/theme.sh {{.Session}}",
]

[[agent]]
name = "designer"
`)

	// Create city.toml that includes the pack and has an inline agent.
	writeFile(t, dir, "city.toml", `
[workspace]
name = "global-test"
includes = ["packs/ui"]

[[agent]]
name = "coder"
`)

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Should have 2 explicit agents: designer (from pack) + coder (inline).
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 2 {
		t.Fatalf("got %d explicit agents, want 2", len(explicit))
	}

	packDir := filepath.Join(dir, "packs/ui")
	wantCmd := packDir + "/theme.sh {{.Session}}"

	// Both explicit agents should have the global session_live command.
	for _, a := range explicit {
		if len(a.SessionLive) != 1 {
			t.Errorf("agent %q: got %d SessionLive, want 1", a.Name, len(a.SessionLive))
			continue
		}
		if a.SessionLive[0] != wantCmd {
			t.Errorf("agent %q: SessionLive[0] = %q, want %q", a.Name, a.SessionLive[0], wantCmd)
		}
	}
}

// TestLoadWithIncludes_ImplicitImportCollisionHardStops verifies that the
// composer rejects a city whose explicit [imports.<name>] would shadow a
// bootstrap implicit-import pack. Prior behavior was silent shadowing on
// upgrade; v0.15.1 hard-stops with a diagnostic directing the operator to
// rename one side.
func TestLoadWithIncludes_ImplicitImportCollisionHardStops(t *testing.T) {
	gcHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(gcHome, "implicit-import.toml"), []byte(`
schema = 1

[imports.core]
source = "github.com/gastownhall/gc-core"
version = "0.1.0"
commit = "deadbeef"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_HOME", gcHome)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(`
[workspace]
name = "test"

[imports.core]
source = "github.com/me/my-core"
version = "1.0.0"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err == nil {
		t.Fatal("LoadWithIncludes should fail on implicit-import collision")
	}
	msg := err.Error()
	if !strings.Contains(msg, "shadows the bootstrap implicit import") {
		t.Fatalf("error missing diagnostic: %v", err)
	}
	if !strings.Contains(msg, "core") {
		t.Fatalf("error should name the colliding import: %v", err)
	}
	if !strings.Contains(msg, "rename one side") {
		t.Fatalf("error should suggest remediation: %v", err)
	}
}

// TestLoadWithIncludes_NoImplicitImportCollisionSucceeds verifies the
// composer does not error when the city declares unrelated imports
// alongside bootstrap implicit imports.
func TestLoadWithIncludes_NoImplicitImportCollisionSucceeds(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	coreCacheDir := GlobalRepoCachePath(gcHome, "github.com/gastownhall/gc-core", "deadbeef")
	if err := os.MkdirAll(coreCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreCacheDir, "pack.toml"), []byte(`
[pack]
name = "core"
schema = 1
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(gcHome, "implicit-import.toml"), []byte(`
schema = 1

[imports.core]
source = "github.com/gastownhall/gc-core"
version = "0.1.0"
commit = "deadbeef"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	myteamDir := filepath.Join(dir, "packs", "myteam")
	if err := os.MkdirAll(myteamDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(myteamDir, "pack.toml"), []byte(`
[pack]
name = "myteam"
schema = 1
`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(`
[workspace]
name = "test"

[imports.myteam]
source = "./packs/myteam"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if _, ok := cfg.Imports["core"]; !ok {
		t.Fatalf("implicit core import should still splice in when no collision: imports=%v", cfg.Imports)
	}
	if _, ok := cfg.Imports["myteam"]; !ok {
		t.Fatalf("explicit myteam import should be preserved: imports=%v", cfg.Imports)
	}
}

// TestPopulateAgentLocalAssetDirsForDeclaredAgent verifies that an
// agent declared explicitly in city.toml gets its SkillsDir populated
// from agents/<name>/skills/ at compose time. Without this, the
// materializer and collision validator see an empty SkillsDir for
// every city.toml-declared agent and silently drop agent-local
// skills. Regression for the bug found during Phase 4 smoke testing.
func TestPopulateAgentLocalAssetDirsForDeclaredAgent(t *testing.T) {
	dir := t.TempDir()

	// agents/mayor/skills/ exists on disk.
	skillsDir := filepath.Join(dir, "agents", "mayor", "skills", "plan")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// agents/mayor/mcp/ exists too — verify both get populated.
	mcpDir := filepath.Join(dir, "agents", "mayor", "mcp")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// City.toml declares mayor explicitly — this path doesn't go
	// through DiscoverPackAgents, so historically SkillsDir stayed
	// empty for this agent.
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(`
[workspace]
name = "test"
provider = "claude"

[providers.claude]
base = "builtin:claude"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	var mayor *Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "mayor" {
			mayor = &cfg.Agents[i]
			break
		}
	}
	if mayor == nil {
		t.Fatal("mayor agent missing from loaded config")
	}
	wantSkills := filepath.Join(dir, "agents", "mayor", "skills")
	if mayor.SkillsDir != wantSkills {
		t.Errorf("mayor.SkillsDir = %q, want %q", mayor.SkillsDir, wantSkills)
	}
	wantMCP := filepath.Join(dir, "agents", "mayor", "mcp")
	if mayor.MCPDir != wantMCP {
		t.Errorf("mayor.MCPDir = %q, want %q", mayor.MCPDir, wantMCP)
	}
}

// TestPopulateAgentLocalAssetDirsPreservesExisting ensures the
// post-compose enrichment doesn't overwrite a SkillsDir/MCPDir that
// was already set (e.g., by DiscoverPackAgents for a conventional
// pack-agent, or explicitly set elsewhere).
func TestPopulateAgentLocalAssetDirsPreservesExisting(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "mayor", SkillsDir: "/already/set/skills", MCPDir: "/already/set/mcp"},
		},
	}
	populateAgentLocalAssetDirs(fsys.OSFS{}, cfg, "/nonexistent-city-root")
	if cfg.Agents[0].SkillsDir != "/already/set/skills" {
		t.Errorf("SkillsDir overwritten: %q", cfg.Agents[0].SkillsDir)
	}
	if cfg.Agents[0].MCPDir != "/already/set/mcp" {
		t.Errorf("MCPDir overwritten: %q", cfg.Agents[0].MCPDir)
	}
}

func TestLoadWithIncludes_KiroProviderBaseClaudeThroughResolve(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[providers.kiro]
base = "builtin:claude"
command = "kiro-cli"
args = ["chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"]
ready_delay_ms = 5000
process_names = ["kiro-cli", "kiro", "node"]
instructions_file = "AGENTS.md"

[providers.kiro.env]
KIRO_AGENT_MODE = "headless"

[[agent]]
name = "worker"
provider = "kiro"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	spec, ok := cfg.Providers["kiro"]
	if !ok {
		t.Fatal("kiro provider not loaded")
	}
	if spec.Base == nil || *spec.Base != "builtin:claude" {
		t.Fatalf("Base = %v, want builtin:claude", spec.Base)
	}

	var worker *Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "worker" {
			worker = &cfg.Agents[i]
			break
		}
	}
	if worker == nil {
		t.Fatal("worker agent not found")
	}

	rp, err := ResolveProvider(worker, &cfg.Workspace, cfg.Providers, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "kiro-cli" {
		t.Errorf("Command = %q, want kiro", rp.Command)
	}
	if rp.BuiltinAncestor != "claude" {
		t.Errorf("BuiltinAncestor = %q, want claude", rp.BuiltinAncestor)
	}
	if rp.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want AGENTS.md (kiro override)", rp.InstructionsFile)
	}
	if rp.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want --resume (inherited from claude)", rp.ResumeFlag)
	}
	if rp.SessionIDFlag != "--session-id" {
		t.Errorf("SessionIDFlag = %q, want --session-id (inherited from claude)", rp.SessionIDFlag)
	}
	if !rp.SupportsHooks {
		t.Error("SupportsHooks = false, want true (inherited from claude)")
	}
	if rp.Env["KIRO_AGENT_MODE"] != "headless" {
		t.Errorf("Env[KIRO_AGENT_MODE] = %q, want headless", rp.Env["KIRO_AGENT_MODE"])
	}
	if rp.PermissionModes == nil || rp.PermissionModes["unrestricted"] != "--dangerously-skip-permissions" {
		t.Errorf("PermissionModes[unrestricted] = %q, want --dangerously-skip-permissions (inherited)", rp.PermissionModes["unrestricted"])
	}
}

func TestLoadWithIncludes_KiroStandaloneProviderThroughResolve(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[providers.kiro]
command = "kiro-cli"
args = ["chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"]
prompt_mode = "arg"
ready_delay_ms = 5000
process_names = ["kiro-cli", "kiro", "node"]
supports_hooks = true
instructions_file = "AGENTS.md"
resume_flag = "--resume"
resume_style = "flag"

[providers.kiro.env]
KIRO_AGENT_MODE = "headless"

[providers.kiro.permission_modes]
unrestricted = "--trust-mode full"
default = "--trust-mode default"

[[agent]]
name = "worker"
provider = "kiro"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	var worker *Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "worker" {
			worker = &cfg.Agents[i]
			break
		}
	}
	if worker == nil {
		t.Fatal("worker agent not found")
	}

	rp, err := ResolveProvider(worker, &cfg.Workspace, cfg.Providers, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Name != "kiro" {
		t.Errorf("Name = %q, want kiro", rp.Name)
	}
	if rp.BuiltinAncestor != "kiro" {
		t.Errorf("BuiltinAncestor = %q, want \"kiro\"", rp.BuiltinAncestor)
	}
	if rp.CommandString() != "kiro-cli chat --no-interactive --agent gascity --trust-all-tools" {
		t.Errorf("CommandString() = %q, want kiro-cli chat --no-interactive --agent gascity --trust-all-tools", rp.CommandString())
	}
	if rp.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000", rp.ReadyDelayMs)
	}
	if !rp.SupportsHooks {
		t.Error("SupportsHooks = false, want true")
	}
	if rp.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want AGENTS.md", rp.InstructionsFile)
	}
	if rp.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want --resume", rp.ResumeFlag)
	}
	if rp.ResumeStyle != "flag" {
		t.Errorf("ResumeStyle = %q, want flag", rp.ResumeStyle)
	}
	if rp.Env["KIRO_AGENT_MODE"] != "headless" {
		t.Errorf("Env[KIRO_AGENT_MODE] = %q, want headless", rp.Env["KIRO_AGENT_MODE"])
	}
	if rp.PermissionModes["unrestricted"] != "--trust-mode full" {
		t.Errorf("PermissionModes[unrestricted] = %q, want --trust-mode full", rp.PermissionModes["unrestricted"])
	}
}

func TestLoadWithIncludes_KiroFragmentOverlay(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["kiro-overlay.toml"]

[workspace]
name = "test"

[providers.kiro]
command = "kiro-cli"
args = ["chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"]
prompt_mode = "arg"
ready_delay_ms = 5000

[[agent]]
name = "worker"
provider = "kiro"
`)
	fs.Files["/city/kiro-overlay.toml"] = []byte(`
[providers.kiro]
ready_delay_ms = 8000

[providers.kiro.env]
KIRO_AGENT_MODE = "headless"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	kiro, ok := cfg.Providers["kiro"]
	if !ok {
		t.Fatal("kiro provider not loaded")
	}
	if kiro.ReadyDelayMs != 8000 {
		t.Errorf("ReadyDelayMs = %d, want 8000 (fragment override)", kiro.ReadyDelayMs)
	}
	if kiro.Env["KIRO_AGENT_MODE"] != "headless" {
		t.Errorf("Env[KIRO_AGENT_MODE] = %q, want headless (from fragment)", kiro.Env["KIRO_AGENT_MODE"])
	}
	if kiro.Command != "kiro-cli" {
		t.Errorf("Command = %q, want kiro (from root)", kiro.Command)
	}
}

func TestLoadWithIncludes_OrderTrackingDeleteAfterCloseDefaulted(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	p, ok := cfg.Beads.Policies["order_tracking"]
	if !ok {
		t.Fatal("order_tracking policy not present after LoadWithIncludes")
	}
	if p.DeleteAfterClose != DefaultOrderTrackingDeleteAfterClose {
		t.Errorf("order_tracking.delete_after_close = %q, want %q", p.DeleteAfterClose, DefaultOrderTrackingDeleteAfterClose)
	}
}

func TestLoadWithIncludes_OrderTrackingDeleteAfterCloseExplicitPreserved(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[beads.policies.order_tracking]
delete_after_close = "48h"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	p := cfg.Beads.Policies["order_tracking"]
	if p.DeleteAfterClose != "48h" {
		t.Errorf("order_tracking.delete_after_close = %q, want 48h (explicit value must not be overridden)", p.DeleteAfterClose)
	}
}

// TestLoadWithIncludesSkipsBundledImportsOnNonOSFS pins the hermetic-load
// contract: bundled builtin sources only exist on the real filesystem (the
// user-global cache), so fake-FS loads compose without them instead of
// failing resolution.
func TestLoadWithIncludesSkipsBundledImportsOnNonOSFS(t *testing.T) {
	coreSource, ok := builtinpacks.Source("core")
	if !ok {
		t.Fatal("bundled core pack not registered")
	}
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "test"
schema = 2

[imports.core]
source = "` + coreSource + `"
version = "` + BundledPackImportVersion + `"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if dir := cfg.PackDirByName("core"); dir != "" {
		t.Errorf("PackDirByName(core) = %q, want empty on fake FS", dir)
	}
}

// TestLoadWithIncludes_FragmentAgentDefaultsUpstreamPropagates verifies that an
// [agent_defaults].upstream defined in a fragment survives mergeAgentDefaults
// and is applied to agents with no explicit upstream. Before the merge fix the
// fragment-defined upstream was silently dropped (mergeAgentDefaults folded
// provider/model/wake_mode/default_sling_formula but not upstream), so the
// agent fell back to the ambient serving environment.
func TestLoadWithIncludes_FragmentAgentDefaultsUpstreamPropagates(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["defaults.toml"]

[workspace]
name = "test"

[[agent]]
name = "worker"
`)
	fs.Files["/city/defaults.toml"] = []byte(`
[agent_defaults]
upstream = "groq-prod"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.AgentDefaults.Upstream != "groq-prod" {
		t.Errorf("AgentDefaults.Upstream = %q, want %q", cfg.AgentDefaults.Upstream, "groq-prod")
	}
	explicit := explicitAgents(cfg.Agents)
	for _, a := range explicit {
		if a.Name == "worker" {
			if a.Upstream != "groq-prod" {
				t.Errorf("worker Upstream = %q, want %q", a.Upstream, "groq-prod")
			}
			return
		}
	}
	t.Error("worker agent not found")
}

// TestLoadWithIncludes_AgentDefaultsUpstreamRedefinitionWarns verifies that when
// two fragments each set [agent_defaults].upstream, the later layer wins and a
// redefinition warning is emitted, matching the behavior of the sibling scalar
// fields (provider/model/wake_mode/default_sling_formula) in mergeAgentDefaults.
func TestLoadWithIncludes_AgentDefaultsUpstreamRedefinitionWarns(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["a.toml", "b.toml"]

[workspace]
name = "test"

[[agent]]
name = "worker"
`)
	fs.Files["/city/a.toml"] = []byte(`
[agent_defaults]
upstream = "groq-prod"
`)
	fs.Files["/city/b.toml"] = []byte(`
[agent_defaults]
upstream = "fireworks-prod"
`)
	cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.AgentDefaults.Upstream != "fireworks-prod" {
		t.Errorf("AgentDefaults.Upstream = %q, want later-layer %q", cfg.AgentDefaults.Upstream, "fireworks-prod")
	}
	if !containsWarningPrefix(prov.Warnings, "agent_defaults.upstream redefined by") {
		t.Errorf("missing agent_defaults.upstream redefinition warning in %v", prov.Warnings)
	}
}

// TestLoadWithIncludes_AgentDefaultsAliasUpstreamFolds verifies that a legacy
// [agents].upstream alias folds into the canonical [agent_defaults] target via
// mergeAgentDefaultsAliasPreferCanonical and reaches agents. Before the fold fix
// the alias upstream was dropped while the sibling alias keys
// (provider/model/wake_mode/default_sling_formula) folded correctly.
func TestLoadWithIncludes_AgentDefaultsAliasUpstreamFolds(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["defaults.toml"]

[workspace]
name = "test"

[[agent]]
name = "worker"
`)
	fs.Files["/city/defaults.toml"] = []byte(`
[agents]
upstream = "groq-prod"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if cfg.AgentDefaults.Upstream != "groq-prod" {
		t.Errorf("AgentDefaults.Upstream = %q, want %q", cfg.AgentDefaults.Upstream, "groq-prod")
	}
	if !reflect.DeepEqual(cfg.AgentsDefaults, AgentDefaults{}) {
		t.Errorf("AgentsDefaults = %#v, want zero value after normalization", cfg.AgentsDefaults)
	}
	explicit := explicitAgents(cfg.Agents)
	for _, a := range explicit {
		if a.Name == "worker" {
			if a.Upstream != "groq-prod" {
				t.Errorf("worker Upstream = %q, want %q", a.Upstream, "groq-prod")
			}
			return
		}
	}
	t.Error("worker agent not found")
}

func TestProviderSkillVendorsIncludeAndCache(t *testing.T) {
	for _, list := range []string{`["codex"]`, "[]"} {
		fs := fsys.NewFake()
		fs.Files["/city/city.toml"] = []byte(`
include = ["override.toml"]
[workspace]
name = "test"
[providers.launcher]
base = ""
command = "launcher"
skill_vendors = ["claude"]
`)
		fs.Files["/city/override.toml"] = []byte("[providers.launcher]\nskill_vendors = " + list)
		cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
		if err != nil {
			t.Fatal(err)
		}
		got := cfg.Providers["launcher"].SkillVendors
		if got == nil || (list == "[]" && len(got) != 0) || (list != "[]" && (len(got) != 1 || got[0] != "codex")) {
			t.Fatalf("include vendors = %#v for %s", got, list)
		}
		first, ok := ResolvedProviderCached(cfg, "launcher")
		if !ok || !reflect.DeepEqual(first.SkillVendors, got) {
			t.Fatalf("cached vendors = %#v, want %#v", first.SkillVendors, got)
		}
		if len(first.SkillVendors) > 0 {
			first.SkillVendors[0] = "gemini"
			second, _ := ResolvedProviderCached(cfg, "launcher")
			if second.SkillVendors[0] != "codex" {
				t.Fatal("cache poisoned through returned slice")
			}
		}
	}
}
