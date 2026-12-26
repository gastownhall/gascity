package config

import (
	"bytes"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/fsys"
)

func ptrStr(s string) *string { return &s }
func ptrBool(b bool) *bool    { return &b }
func ptrInt(n int) *int       { return &n }

func TestProviderSkillVendorsPatch(t *testing.T) {
	for _, replace := range []bool{false, true} {
		for _, vendors := range [][]string{{"codex"}, {}} {
			cfg := &City{Providers: map[string]ProviderSpec{"launcher": {Command: "launcher", SkillVendors: []string{"claude"}}}}
			if err := ApplyPatches(cfg, Patches{Providers: []ProviderPatch{{Name: "launcher", Replace: replace, SkillVendors: vendors}}}); err != nil {
				t.Fatal(err)
			}
			got := cfg.Providers["launcher"].SkillVendors
			if len(got) != len(vendors) || got == nil {
				t.Fatalf("patched vendors = %#v, want %#v", got, vendors)
			}
			if len(vendors) > 0 {
				vendors[0] = "gemini"
				if got[0] != "codex" {
					t.Fatal("patch aliases caller's vendors")
				}
			}
		}
	}
}

func TestApplyPatches_AgentSuspend(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "mayor"},
			{Name: "polecat", Dir: "hw"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Dir: "hw", Name: "polecat", Suspended: ptrBool(true)},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if !cfg.Agents[1].Suspended {
		t.Error("polecat should be suspended")
	}
	if cfg.Agents[0].Suspended {
		t.Error("mayor should not be suspended")
	}
}

func TestApplyPatches_AgentPool(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "polecat", Dir: "hw", MinActiveSessions: ptrInt(0), MaxActiveSessions: ptrInt(3), ScaleCheck: "echo 1"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Dir: "hw", Name: "polecat", Pool: &PoolOverride{Max: ptrInt(10)}},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].MaxActiveSessions == nil || *cfg.Agents[0].MaxActiveSessions != 10 {
		t.Errorf("MaxActiveSessions = %v, want 10", cfg.Agents[0].MaxActiveSessions)
	}
	// Unchanged fields preserved.
	if cfg.Agents[0].MinActiveSessions == nil || *cfg.Agents[0].MinActiveSessions != 0 {
		t.Errorf("MinActiveSessions = %v, want 0", cfg.Agents[0].MinActiveSessions)
	}
	if cfg.Agents[0].ScaleCheck != "echo 1" {
		t.Errorf("ScaleCheck = %q, want %q", cfg.Agents[0].ScaleCheck, "echo 1")
	}
}

func TestApplyPatches_AgentPoolCreate(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "worker", Dir: "hw"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Dir: "hw", Name: "worker", Pool: &PoolOverride{Min: ptrInt(1), Max: ptrInt(5)}},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].MaxActiveSessions == nil {
		t.Fatal("MaxActiveSessions should be set")
	}
	if *cfg.Agents[0].MinActiveSessions != 1 || *cfg.Agents[0].MaxActiveSessions != 5 {
		t.Errorf("sessions = {Min:%v, Max:%v}, want {1, 5}",
			cfg.Agents[0].MinActiveSessions, cfg.Agents[0].MaxActiveSessions)
	}
}

func TestApplyPatches_AgentEnv(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "worker", Env: map[string]string{"A": "1", "B": "2"}},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{
				Name: "worker",
				Env:  map[string]string{"B": "override", "C": "3"},
			},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	env := cfg.Agents[0].Env
	if env["A"] != "1" {
		t.Errorf("A = %q, want %q", env["A"], "1")
	}
	if env["B"] != "override" {
		t.Errorf("B = %q, want %q", env["B"], "override")
	}
	if env["C"] != "3" {
		t.Errorf("C = %q, want %q", env["C"], "3")
	}
}

func TestApplyPatches_AgentEnvRemove(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "worker", Env: map[string]string{"A": "1", "B": "2", "C": "3"}},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Name: "worker", EnvRemove: []string{"B", "C"}},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	env := cfg.Agents[0].Env
	if _, ok := env["B"]; ok {
		t.Error("B should be removed")
	}
	if _, ok := env["C"]; ok {
		t.Error("C should be removed")
	}
	if env["A"] != "1" {
		t.Errorf("A = %q, want %q", env["A"], "1")
	}
}

func TestApplyPatches_AgentScalars(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "worker", PromptTemplate: "old.md", Provider: "claude"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{
				Name:           "worker",
				PromptTemplate: ptrStr("new.md"),
				Provider:       ptrStr("gemini"),
				PreStart:       []string{"echo setup"},
			},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	a := cfg.Agents[0]
	if a.PromptTemplate != "new.md" {
		t.Errorf("PromptTemplate = %q, want %q", a.PromptTemplate, "new.md")
	}
	if a.Provider != "gemini" {
		t.Errorf("Provider = %q, want %q", a.Provider, "gemini")
	}
	if len(a.PreStart) != 1 || a.PreStart[0] != "echo setup" {
		t.Errorf("PreStart = %v, want [echo setup]", a.PreStart)
	}
}

func TestApplyPatches_AgentRigWildcard(t *testing.T) {
	cfg := &City{Agents: []Agent{
		{Name: "polecat", Provider: "old-city", Env: map[string]string{"KEEP": "1"}},
		{Name: "polecat", Dir: "rig-a", Provider: "old-a"},
		{Name: "polecat", Dir: "rig-b", Provider: "old-b", OptionDefaults: map[string]string{"old": "x"}},
		{Name: "polecat", Dir: "rig-c", Provider: "old-c"},
		{Name: "other", Dir: "rig-c", Provider: "stay"},
	}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{
		Name:           "polecat",
		Rig:            "*",
		Provider:       ptrStr("llama"),
		Env:            map[string]string{"PATCHED": "yes"},
		OptionDefaults: map[string]string{"model": "sonnet"},
	}}})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	matched := 0
	for _, a := range cfg.Agents {
		if a.Name != "polecat" {
			if a.Provider != "stay" {
				t.Fatalf("non-target provider = %q, want stay", a.Provider)
			}
			continue
		}
		matched++
		if a.Provider != "llama" {
			t.Fatalf("provider = %q, want llama", a.Provider)
		}
		if a.Env["PATCHED"] != "yes" {
			t.Fatalf("Env[PATCHED] = %q, want yes", a.Env["PATCHED"])
		}
		if a.OptionDefaults["model"] != "sonnet" {
			t.Fatalf("OptionDefaults[model] = %q, want sonnet", a.OptionDefaults["model"])
		}
	}
	if matched != 4 {
		t.Fatalf("matched agents = %d, want 4", matched)
	}
}

func TestApplyPatches_AgentRigWildcardNoMatch(t *testing.T) {
	cfg := &City{Agents: []Agent{{Name: "mayor"}}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{Name: "polecat", Rig: "*", Suspended: ptrBool(true)}}})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "*/polecat") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %q, want wildcard not found", err)
	}
}

func TestApplyPatches_AgentRigSpecificNewSyntax(t *testing.T) {
	cfg := &City{Agents: []Agent{{Name: "polecat"}, {Name: "polecat", Dir: "rigA"}, {Name: "polecat", Dir: "rigB"}}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{Name: "polecat", Rig: "rigA", Suspended: ptrBool(true)}}})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[1].Suspended != true {
		t.Fatal("rigA agent not patched")
	}
	if cfg.Agents[0].Suspended || cfg.Agents[2].Suspended {
		t.Fatal("non-rigA agents should stay unchanged")
	}
}

func TestApplyPatches_AgentRigLegacyDirStillWorks(t *testing.T) {
	cfg := &City{Agents: []Agent{{Name: "polecat", Dir: "rigA"}, {Name: "polecat", Dir: "rigB"}}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{Name: "polecat", Dir: "rigA", Provider: ptrStr("llama")}}})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].Provider != "llama" {
		t.Fatalf("rigA provider = %q, want llama", cfg.Agents[0].Provider)
	}
	if cfg.Agents[1].Provider == "llama" {
		t.Fatal("rigB should stay unchanged")
	}
}

func TestApplyPatches_AgentRigAndDirConflict(t *testing.T) {
	cfg := &City{Agents: []Agent{{Name: "polecat", Dir: "rigA"}}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{Name: "polecat", Dir: "rigA", Rig: "rigB"}}})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "use only one of dir or rig") {
		t.Fatalf("error = %q", err)
	}
}

// TestAgentPatch_Validate covers the write-boundary identity guard that the
// HTTP patch API and the config editor both call before persisting a patch:
// Name is required, and the legacy Dir key and the newer Rig key (including the
// "*" wildcard) are mutually exclusive. A dir+rig patch would hard-fail the
// next config load, so it must be rejected fail-fast rather than written.
func TestAgentPatch_Validate(t *testing.T) {
	tests := []struct {
		name    string
		patch   AgentPatch
		wantErr string // substring; empty means Validate must return nil
	}{
		{name: "name only (city scope)", patch: AgentPatch{Name: "worker"}},
		{name: "dir only (legacy rig key)", patch: AgentPatch{Dir: "rigA", Name: "worker"}},
		{name: "rig only (new key)", patch: AgentPatch{Rig: "rigA", Name: "worker"}},
		{name: "wildcard only", patch: AgentPatch{Rig: "*", Name: "worker"}},
		{name: "missing name", patch: AgentPatch{Dir: "rigA"}, wantErr: "name is required"},
		{name: "dir and rig", patch: AgentPatch{Dir: "rigA", Rig: "rigB", Name: "worker"}, wantErr: "use only one of dir or rig"},
		{name: "dir and wildcard rig", patch: AgentPatch{Dir: "rigA", Rig: "*", Name: "worker"}, wantErr: "use only one of dir or rig"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.patch.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %q, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestApplyPatches_AgentCityScopedUnchanged(t *testing.T) {
	cfg := &City{Agents: []Agent{{Name: "polecat"}, {Name: "polecat", Dir: "rigA"}}}
	err := ApplyPatches(cfg, Patches{Agents: []AgentPatch{{Name: "polecat", Suspended: ptrBool(true)}}})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if !cfg.Agents[0].Suspended {
		t.Fatal("city-scoped agent should match")
	}
	if cfg.Agents[1].Suspended {
		t.Fatal("rig-scoped agent should not match city-scoped patch")
	}
}

func TestApplyPatches_AgentInjectFragmentsPresenceAware(t *testing.T) {
	t.Run("nil pointer leaves baseline unchanged", func(t *testing.T) {
		cfg := &City{
			Agents: []Agent{{Name: "worker", InjectFragments: []string{"baseline"}}},
		}
		if err := ApplyPatches(cfg, Patches{
			Agents: []AgentPatch{{Name: "worker", Provider: ptrStr("claude")}},
		}); err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		got := cfg.Agents[0].InjectFragments
		if len(got) != 1 || got[0] != "baseline" {
			t.Errorf("InjectFragments = %v, want [baseline] (unchanged)", got)
		}
	})

	t.Run("empty slice clears the list", func(t *testing.T) {
		cfg := &City{
			Agents: []Agent{{Name: "worker", InjectFragments: []string{"baseline"}}},
		}
		if err := ApplyPatches(cfg, Patches{
			Agents: []AgentPatch{{Name: "worker", InjectFragments: Fragments()}},
		}); err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		got := cfg.Agents[0].InjectFragments
		if len(got) != 0 {
			t.Errorf("InjectFragments = %v, want empty (cleared)", got)
		}
	})

	t.Run("populated slice replaces the list", func(t *testing.T) {
		cfg := &City{
			Agents: []Agent{{Name: "worker", InjectFragments: []string{"baseline"}}},
		}
		if err := ApplyPatches(cfg, Patches{
			Agents: []AgentPatch{{Name: "worker", InjectFragments: Fragments("frag-a", "frag-b")}},
		}); err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		got := cfg.Agents[0].InjectFragments
		if len(got) != 2 || got[0] != "frag-a" || got[1] != "frag-b" {
			t.Errorf("InjectFragments = %v, want [frag-a frag-b]", got)
		}
	})
}

// TestAgentPatchInjectFragmentsTOMLRoundtrip pins the encoding contract
// that makes presence-aware clear actually work end-to-end. Without the
// *[]string change, the empty-slice case below would round-trip as if
// the key were absent (omitempty drops `inject_fragments = []` on
// encode), and a downstream reader could not distinguish "leave
// unchanged" from "clear".
func TestAgentPatchInjectFragmentsTOMLRoundtrip(t *testing.T) {
	t.Run("nil pointer is omitted on encode", func(t *testing.T) {
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(AgentPatch{Name: "worker"}); err != nil {
			t.Fatalf("encode: %v", err)
		}
		if strings.Contains(buf.String(), "inject_fragments") {
			t.Errorf("encoded output should omit inject_fragments when nil; got:\n%s", buf.String())
		}
		var decoded AgentPatch
		if _, err := toml.Decode(buf.String(), &decoded); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if decoded.InjectFragments != nil {
			t.Errorf("decoded InjectFragments = %v, want nil", *decoded.InjectFragments)
		}
	})

	t.Run("empty slice round-trips as inject_fragments = []", func(t *testing.T) {
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(AgentPatch{Name: "worker", InjectFragments: Fragments()}); err != nil {
			t.Fatalf("encode: %v", err)
		}
		if !strings.Contains(buf.String(), "inject_fragments = []") {
			t.Errorf("encoded output should contain `inject_fragments = []`; got:\n%s", buf.String())
		}
		var decoded AgentPatch
		if _, err := toml.Decode(buf.String(), &decoded); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if decoded.InjectFragments == nil {
			t.Fatal("decoded InjectFragments is nil; want non-nil empty slice (clear signal)")
		}
		if len(*decoded.InjectFragments) != 0 {
			t.Errorf("decoded InjectFragments = %v, want empty slice", *decoded.InjectFragments)
		}
	})

	t.Run("populated slice round-trips intact", func(t *testing.T) {
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(AgentPatch{Name: "worker", InjectFragments: Fragments("frag-a", "frag-b")}); err != nil {
			t.Fatalf("encode: %v", err)
		}
		var decoded AgentPatch
		if _, err := toml.Decode(buf.String(), &decoded); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if decoded.InjectFragments == nil {
			t.Fatal("decoded InjectFragments is nil; want pointer to populated slice")
		}
		got := *decoded.InjectFragments
		if len(got) != 2 || got[0] != "frag-a" || got[1] != "frag-b" {
			t.Errorf("decoded InjectFragments = %v, want [frag-a frag-b]", got)
		}
	})
}

func TestAgentOverrideInjectFragmentsPresenceAware(t *testing.T) {
	t.Run("absent key leaves baseline unchanged", func(t *testing.T) {
		a := &Agent{Name: "worker", InjectFragments: []string{"baseline"}}
		var override AgentOverride
		if _, err := toml.Decode(`agent = "worker"`, &override); err != nil {
			t.Fatalf("decode: %v", err)
		}
		applyAgentOverride(a, &override)
		got := a.InjectFragments
		if len(got) != 1 || got[0] != "baseline" {
			t.Errorf("InjectFragments = %v, want [baseline] (unchanged)", got)
		}
	})

	t.Run("empty list clears the list", func(t *testing.T) {
		a := &Agent{Name: "worker", InjectFragments: []string{"baseline"}}
		var override AgentOverride
		if _, err := toml.Decode("agent = \"worker\"\ninject_fragments = []", &override); err != nil {
			t.Fatalf("decode: %v", err)
		}
		applyAgentOverride(a, &override)
		if len(a.InjectFragments) != 0 {
			t.Errorf("InjectFragments = %v, want empty (cleared)", a.InjectFragments)
		}
	})

	t.Run("populated list replaces the list", func(t *testing.T) {
		a := &Agent{Name: "worker", InjectFragments: []string{"baseline"}}
		var override AgentOverride
		if _, err := toml.Decode("agent = \"worker\"\ninject_fragments = [\"frag-a\", \"frag-b\"]", &override); err != nil {
			t.Fatalf("decode: %v", err)
		}
		applyAgentOverride(a, &override)
		got := a.InjectFragments
		if len(got) != 2 || got[0] != "frag-a" || got[1] != "frag-b" {
			t.Errorf("InjectFragments = %v, want [frag-a frag-b]", got)
		}
	})
}

func TestApplyPatches_AgentNotFound(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "mayor"}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Dir: "hw", Name: "polecat", Suspended: ptrBool(true)},
		},
	})
	if err == nil {
		t.Fatal("expected error for nonexistent agent")
	}
	if !strings.Contains(err.Error(), "hw/polecat") {
		t.Errorf("error = %q, want mention of hw/polecat", err)
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want mention of 'not found'", err)
	}
}

func TestApplyPatches_AgentNameRequired(t *testing.T) {
	cfg := &City{}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{Suspended: ptrBool(true)}},
	})
	if err == nil {
		t.Fatal("expected error for missing name")
	}
	if !strings.Contains(err.Error(), "name is required") {
		t.Errorf("error = %q, want 'name is required'", err)
	}
}

func TestApplyPatches_RigPath(t *testing.T) {
	cfg := &City{
		Rigs: []Rig{
			{Name: "hw", Path: "/old/path"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Rigs: []RigPatch{
			{Name: "hw", Path: ptrStr("/new/path")},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Rigs[0].Path != "/new/path" {
		t.Errorf("Path = %q, want %q", cfg.Rigs[0].Path, "/new/path")
	}
}

func TestApplyPatches_RigDefaultBranch(t *testing.T) {
	cfg := &City{
		Rigs: []Rig{{Name: "scamper", Path: "/scamper", DefaultBranch: "master"}},
	}
	err := ApplyPatches(cfg, Patches{
		Rigs: []RigPatch{
			{Name: "scamper", DefaultBranch: ptrStr("develop")},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Rigs[0].DefaultBranch != "develop" {
		t.Errorf("DefaultBranch = %q, want %q", cfg.Rigs[0].DefaultBranch, "develop")
	}
}

func TestApplyPatches_RigSuspend(t *testing.T) {
	cfg := &City{
		Rigs: []Rig{{Name: "hw", Path: "/path"}},
	}
	err := ApplyPatches(cfg, Patches{
		Rigs: []RigPatch{
			{Name: "hw", Suspended: ptrBool(true)},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if !cfg.Rigs[0].Suspended {
		t.Error("rig should be suspended")
	}
}

func TestApplyRigPatchFormulaVars(t *testing.T) {
	t.Run("adds keys to a rig with no existing formula_vars", func(t *testing.T) {
		cfg := &City{Rigs: []Rig{{Name: "mo", Path: "/mo"}}}
		err := ApplyPatches(cfg, Patches{
			Rigs: []RigPatch{{
				Name:        "mo",
				FormulaVars: map[string]string{"test_command": "make test-fast"},
			}},
		})
		if err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		if got := cfg.Rigs[0].FormulaVars["test_command"]; got != "make test-fast" {
			t.Errorf("FormulaVars[test_command] = %q, want %q", got, "make test-fast")
		}
	})

	t.Run("patch keys win over existing rig keys", func(t *testing.T) {
		cfg := &City{Rigs: []Rig{{
			Name:        "mo",
			Path:        "/mo",
			FormulaVars: map[string]string{"test_command": "go test ./...", "lint_command": "golangci-lint"},
		}}}
		err := ApplyPatches(cfg, Patches{
			Rigs: []RigPatch{{
				Name:        "mo",
				FormulaVars: map[string]string{"test_command": "make test-fast"},
			}},
		})
		if err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		if got := cfg.Rigs[0].FormulaVars["test_command"]; got != "make test-fast" {
			t.Errorf("FormulaVars[test_command] = %q, want %q (patch overrides)", got, "make test-fast")
		}
		if got := cfg.Rigs[0].FormulaVars["lint_command"]; got != "golangci-lint" {
			t.Errorf("FormulaVars[lint_command] = %q, want %q (untouched)", got, "golangci-lint")
		}
	})

	t.Run("empty patch leaves existing formula_vars unchanged", func(t *testing.T) {
		cfg := &City{Rigs: []Rig{{
			Name:        "mo",
			Path:        "/mo",
			FormulaVars: map[string]string{"test_command": "go test ./..."},
		}}}
		err := ApplyPatches(cfg, Patches{
			Rigs: []RigPatch{{Name: "mo", Suspended: ptrBool(true)}},
		})
		if err != nil {
			t.Fatalf("ApplyPatches: %v", err)
		}
		if got := cfg.Rigs[0].FormulaVars["test_command"]; got != "go test ./..." {
			t.Errorf("FormulaVars[test_command] = %q, want %q (untouched)", got, "go test ./...")
		}
	})
}

func TestApplyPatches_RigNotFound(t *testing.T) {
	cfg := &City{
		Rigs: []Rig{{Name: "hw", Path: "/path"}},
	}
	err := ApplyPatches(cfg, Patches{
		Rigs: []RigPatch{
			{Name: "missing", Path: ptrStr("/new")},
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Errorf("error = %q, want mention of 'missing'", err)
	}
}

func TestApplyPatches_ProviderDeepMerge(t *testing.T) {
	cfg := &City{
		Providers: map[string]ProviderSpec{
			"custom": {
				Command:    "agent",
				ACPCommand: "agent-acp",
				ACPArgs:    []string{"serve"},
				PromptMode: "arg",
				Env:        map[string]string{"KEY": "val"},
			},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Providers: []ProviderPatch{
			{
				Name:       "custom",
				Command:    ptrStr("new-agent"),
				ACPCommand: ptrStr("new-agent-acp"),
				ACPArgs:    []string{"rpc", "--stdio"},
				Env:        map[string]string{"KEY2": "val2"},
				EnvRemove:  []string{"KEY"},
			},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	p := cfg.Providers["custom"]
	if p.Command != "new-agent" {
		t.Errorf("Command = %q, want %q", p.Command, "new-agent")
	}
	if p.ACPCommand != "new-agent-acp" {
		t.Errorf("ACPCommand = %q, want %q", p.ACPCommand, "new-agent-acp")
	}
	if got := strings.Join(p.ACPArgs, " "); got != "rpc --stdio" {
		t.Errorf("ACPArgs = %q, want %q", got, "rpc --stdio")
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q (unchanged)", p.PromptMode, "arg")
	}
	if p.Env["KEY2"] != "val2" {
		t.Errorf("KEY2 = %q, want %q", p.Env["KEY2"], "val2")
	}
	if _, ok := p.Env["KEY"]; ok {
		t.Error("KEY should be removed")
	}
}

func TestApplyPatches_ProviderReplace(t *testing.T) {
	cfg := &City{
		Providers: map[string]ProviderSpec{
			"custom": {
				Command:    "old-agent",
				ACPCommand: "old-agent-acp",
				ACPArgs:    []string{"serve"},
				PromptMode: "arg",
				Env:        map[string]string{"SECRET": "hidden"},
			},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Providers: []ProviderPatch{
			{
				Name:       "custom",
				Replace:    true,
				Command:    ptrStr("new-agent"),
				ACPCommand: ptrStr("new-agent-acp"),
				ACPArgs:    []string{"rpc"},
			},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	p := cfg.Providers["custom"]
	if p.Command != "new-agent" {
		t.Errorf("Command = %q, want %q", p.Command, "new-agent")
	}
	if p.ACPCommand != "new-agent-acp" {
		t.Errorf("ACPCommand = %q, want %q", p.ACPCommand, "new-agent-acp")
	}
	if got := strings.Join(p.ACPArgs, " "); got != "rpc" {
		t.Errorf("ACPArgs = %q, want %q", got, "rpc")
	}
	// Replace clears fields not in patch.
	if p.PromptMode != "" {
		t.Errorf("PromptMode = %q, want empty (replaced)", p.PromptMode)
	}
	if len(p.Env) != 0 {
		t.Errorf("Env = %v, want empty (replaced)", p.Env)
	}
}

func TestApplyPatches_ProviderNotFound(t *testing.T) {
	cfg := &City{
		Providers: map[string]ProviderSpec{},
	}
	err := ApplyPatches(cfg, Patches{
		Providers: []ProviderPatch{
			{Name: "missing", Command: ptrStr("cmd")},
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Errorf("error = %q, want mention of 'missing'", err)
	}
}

func TestApplyPatches_Empty(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "mayor"}},
	}
	err := ApplyPatches(cfg, Patches{})
	if err != nil {
		t.Fatalf("ApplyPatches on empty: %v", err)
	}
}

func TestLoadWithIncludes_PatchesFromFragment(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["prod.toml"]

[workspace]
name = "test"

[[agent]]
name = "polecat"
dir = "hw"

[[agent]]
name = "mayor"
`)
	fs.Files["/city/prod.toml"] = []byte(`
[[patches.agent]]
dir = "hw"
name = "polecat"
suspended = true
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	// Patches should be applied: polecat suspended.
	for _, a := range cfg.Agents {
		if a.Dir == "hw" && a.Name == "polecat" {
			if !a.Suspended {
				t.Error("polecat should be suspended after patch")
			}
			return
		}
	}
	t.Error("polecat not found in agents")
}

func TestLoadWithIncludes_PatchesFromRoot(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["agents.toml"]

[workspace]
name = "test"

[[patches.agent]]
name = "worker"
suspended = true
`)
	fs.Files["/city/agents.toml"] = []byte(`
[[agent]]
name = "worker"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if !cfg.Agents[0].Suspended {
		t.Error("worker should be suspended after root patch")
	}
	// Patches should be cleared after application.
	if !cfg.Patches.IsEmpty() {
		t.Error("Patches should be cleared after application")
	}
}

func TestLoadWithIncludes_PatchTargetMissing(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "mayor"

[[patches.agent]]
dir = "hw"
name = "ghost"
suspended = true
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected error for patch targeting nonexistent agent")
	}
	if !strings.Contains(err.Error(), "hw/ghost") {
		t.Errorf("error = %q, want mention of hw/ghost", err)
	}
}

func TestPatchesIsEmpty(t *testing.T) {
	if !(&Patches{}).IsEmpty() {
		t.Error("empty Patches should be empty")
	}
	if (&Patches{Agents: []AgentPatch{{Name: "x"}}}).IsEmpty() {
		t.Error("Patches with agents should not be empty")
	}
	if (&Patches{NamedSessions: []NamedSessionPatch{{Template: "mayor"}}}).IsEmpty() {
		t.Error("Patches with named sessions should not be empty")
	}
}

func TestLoadWithIncludes_PatchesNamedSession(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "mayor"

[[named_session]]
template = "mayor"
mode = "on_demand"

[[patches.named_session]]
template = "mayor"
mode = "always"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	sessions := userNamedSessions(cfg.NamedSessions)
	if len(sessions) != 1 {
		t.Fatalf("len(user NamedSessions) = %d, want 1", len(sessions))
	}
	if got := sessions[0].Template; got != "mayor" {
		t.Errorf("Template = %q, want mayor", got)
	}
	if got := sessions[0].Mode; got != "always" {
		t.Errorf("Mode = %q, want always", got)
	}
}

func TestLoadWithIncludes_PatchesNamedSessionByNameWhenTemplateAmbiguous(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "coder"
max_active_sessions = 2

[[named_session]]
name = "alice"
template = "coder"
mode = "on_demand"

[[named_session]]
name = "bob"
template = "coder"
mode = "on_demand"

[[patches.named_session]]
name = "bob"
mode = "always"
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if got := cfg.NamedSessions[0].Mode; got != "on_demand" {
		t.Fatalf("alice mode = %q, want on_demand", got)
	}
	if got := cfg.NamedSessions[1].Mode; got != "always" {
		t.Fatalf("bob mode = %q, want always", got)
	}
}

func TestLoadWithIncludes_PatchNamedSessionTemplateAmbiguous(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[[agent]]
name = "coder"
max_active_sessions = 2

[[named_session]]
name = "alice"
template = "coder"
mode = "on_demand"

[[named_session]]
name = "bob"
template = "coder"
mode = "on_demand"

[[patches.named_session]]
template = "coder"
mode = "always"
`)
	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("expected ambiguous named_session patch error")
	}
	if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), "coder") {
		t.Fatalf("error = %q, want ambiguous coder target", err)
	}
}

func TestApplyPatches_AgentSessionSetup(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:         "worker",
			SessionSetup: []string{"tmux set status old"},
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:         "worker",
			SessionSetup: []string{"tmux set status new", "tmux set mouse on"},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	got := cfg.Agents[0].SessionSetup
	if len(got) != 2 || got[0] != "tmux set status new" || got[1] != "tmux set mouse on" {
		t.Errorf("SessionSetup = %v, want [tmux set status new, tmux set mouse on]", got)
	}
}

func TestApplyPatches_AgentSessionSetupScript(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:               "worker",
			SessionSetupScript: "old-script.sh",
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:               "worker",
			SessionSetupScript: ptrStr("new-script.sh"),
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].SessionSetupScript != "new-script.sh" {
		t.Errorf("SessionSetupScript = %q, want %q", cfg.Agents[0].SessionSetupScript, "new-script.sh")
	}
}

func TestApplyPatches_AgentSessionSetupScriptClear(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:               "worker",
			SessionSetupScript: "old-script.sh",
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:               "worker",
			SessionSetupScript: ptrStr(""),
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].SessionSetupScript != "" {
		t.Errorf("SessionSetupScript = %q, want empty", cfg.Agents[0].SessionSetupScript)
	}
}

func TestApplyPatches_AgentOverlayDir(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "worker", OverlayDir: "old/overlay"}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:       "worker",
			OverlayDir: ptrStr("new/overlay"),
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].OverlayDir != "new/overlay" {
		t.Errorf("OverlayDir = %q, want %q", cfg.Agents[0].OverlayDir, "new/overlay")
	}
}

func TestApplyPatches_AgentOverlayDirClear(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "worker", OverlayDir: "old/overlay"}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:       "worker",
			OverlayDir: ptrStr(""),
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if cfg.Agents[0].OverlayDir != "" {
		t.Errorf("OverlayDir = %q, want empty", cfg.Agents[0].OverlayDir)
	}
}

func TestApplyPatches_AgentInstallAgentHooks(t *testing.T) {
	cfg := &City{
		Workspace: Workspace{Name: "test"},
		Agents:    []Agent{{Name: "polecat", InstallAgentHooks: []string{"claude"}}},
	}
	patches := Patches{
		Agents: []AgentPatch{{
			Name:              "polecat",
			InstallAgentHooks: []string{"gemini", "copilot"},
		}},
	}
	if err := ApplyPatches(cfg, patches); err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	got := cfg.Agents[0].InstallAgentHooks
	if len(got) != 2 || got[0] != "gemini" || got[1] != "copilot" {
		t.Errorf("InstallAgentHooks = %v, want [gemini copilot]", got)
	}
}

func TestApplyPatches_AppendAlone(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:              "worker",
			PreStart:          []string{"base-setup.sh"},
			SessionSetup:      []string{"tmux set status"},
			InstallAgentHooks: []string{"claude"},
			InjectFragments:   []string{"tdd"},
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:                    "worker",
			PreStartAppend:          []string{"extra-setup.sh"},
			SessionSetupAppend:      []string{"tmux set mouse on"},
			InstallAgentHooksAppend: []string{"gemini"},
			InjectFragmentsAppend:   []string{"safety"},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	a := cfg.Agents[0]
	wantPreStart := []string{"base-setup.sh", "extra-setup.sh"}
	if !sliceEqual(a.PreStart, wantPreStart) {
		t.Errorf("PreStart = %v, want %v", a.PreStart, wantPreStart)
	}
	wantSetup := []string{"tmux set status", "tmux set mouse on"}
	if !sliceEqual(a.SessionSetup, wantSetup) {
		t.Errorf("SessionSetup = %v, want %v", a.SessionSetup, wantSetup)
	}
	wantHooks := []string{"claude", "gemini"}
	if !sliceEqual(a.InstallAgentHooks, wantHooks) {
		t.Errorf("InstallAgentHooks = %v, want %v", a.InstallAgentHooks, wantHooks)
	}
	wantFragments := []string{"tdd", "safety"}
	if !sliceEqual(a.InjectFragments, wantFragments) {
		t.Errorf("InjectFragments = %v, want %v", a.InjectFragments, wantFragments)
	}
}

func TestApplyPatches_ReplacePlusAppend(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:     "worker",
			PreStart: []string{"old-a.sh", "old-b.sh"},
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:           "worker",
			PreStart:       []string{"new-base.sh"},
			PreStartAppend: []string{"extra.sh"},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	want := []string{"new-base.sh", "extra.sh"}
	if !sliceEqual(cfg.Agents[0].PreStart, want) {
		t.Errorf("PreStart = %v, want %v", cfg.Agents[0].PreStart, want)
	}
}

func TestApplyPatches_AppendToEmptyBase(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "worker"}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:               "worker",
			PreStartAppend:     []string{"setup.sh"},
			SessionSetupAppend: []string{"tmux set mouse on"},
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	a := cfg.Agents[0]
	if !sliceEqual(a.PreStart, []string{"setup.sh"}) {
		t.Errorf("PreStart = %v, want [setup.sh]", a.PreStart)
	}
	if !sliceEqual(a.SessionSetup, []string{"tmux set mouse on"}) {
		t.Errorf("SessionSetup = %v, want [tmux set mouse on]", a.SessionSetup)
	}
}

func TestApplyPatches_EmptyAppendIsNoop(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:     "worker",
			PreStart: []string{"base.sh"},
		}},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name: "worker",
			// No append fields set — should be no-op.
		}},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if !sliceEqual(cfg.Agents[0].PreStart, []string{"base.sh"}) {
		t.Errorf("PreStart = %v, want [base.sh]", cfg.Agents[0].PreStart)
	}
}

func TestApplyPatches_MultipleAppendStack(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{
			Name:     "worker",
			PreStart: []string{"base.sh"},
		}},
	}
	// Apply first patch.
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:           "worker",
			PreStartAppend: []string{"layer1.sh"},
		}},
	})
	if err != nil {
		t.Fatalf("first ApplyPatches: %v", err)
	}
	// Apply second patch.
	err = ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{{
			Name:           "worker",
			PreStartAppend: []string{"layer2.sh"},
		}},
	})
	if err != nil {
		t.Fatalf("second ApplyPatches: %v", err)
	}
	want := []string{"base.sh", "layer1.sh", "layer2.sh"}
	if !sliceEqual(cfg.Agents[0].PreStart, want) {
		t.Errorf("PreStart = %v, want %v", cfg.Agents[0].PreStart, want)
	}
}

func sliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestApplyPatches_AgentAutoReclaimStaleClaims covers ga-7rj87d FR1/NFR4: the
// flag is opt-in per agent and must flow through the AgentPatch merge path
// (ApplyPatches -> applyAgentPatchFields -> applyAgentMutation).
func TestApplyPatches_AgentAutoReclaimStaleClaims(t *testing.T) {
	cfg := &City{
		Agents: []Agent{
			{Name: "polecat", Dir: "hw"},
		},
	}
	err := ApplyPatches(cfg, Patches{
		Agents: []AgentPatch{
			{Dir: "hw", Name: "polecat", AutoReclaimStaleClaims: ptrBool(true)},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPatches: %v", err)
	}
	if !cfg.Agents[0].AutoReclaimStaleClaims {
		t.Error("polecat should have AutoReclaimStaleClaims enabled after patch")
	}
}

// TestApplyAgentOverride_AutoReclaimStaleClaims covers the rig-override merge
// path (applyAgentOverride), the second of the two merge entry points the
// AGENTS.md field-sync ritual requires alongside AgentPatch.
func TestApplyAgentOverride_AutoReclaimStaleClaims(t *testing.T) {
	a := &Agent{Name: "polecat"}
	applyAgentOverride(a, &AgentOverride{AutoReclaimStaleClaims: ptrBool(true)})
	if !a.AutoReclaimStaleClaims {
		t.Error("AutoReclaimStaleClaims should be true after applyAgentOverride")
	}
}
