package config

import (
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

func TestDetectLegacyV1Surfaces(t *testing.T) {
	cases := []struct {
		name     string
		cfg      *City
		want     int
		contains []string // each warning must contain the corresponding substring (in order)
	}{
		{
			name: "empty config produces no warnings",
			cfg:  &City{},
			want: 0,
		},
		{
			name: "nil config produces no warnings",
			cfg:  nil,
			want: 0,
		},
		{
			name: "agent only",
			cfg: &City{
				Agents: []Agent{{Name: "a"}},
			},
			want:     1,
			contains: []string{"[[agent]] tables are deprecated"},
		},
		{
			name: "packs only",
			cfg: &City{
				Packs: map[string]PackSource{"p": {}},
			},
			want:     1,
			contains: []string{"[packs] is deprecated"},
		},
		{
			name: "workspace.includes only",
			cfg: &City{
				Workspace: Workspace{Includes: []string{"./pack-a"}},
			},
			want:     1,
			contains: []string{"workspace.includes is deprecated"},
		},
		{
			name: "workspace.default_rig_includes only",
			cfg: &City{
				Workspace: Workspace{DefaultRigIncludes: []string{"./pack-b"}},
			},
			want:     1,
			contains: []string{"workspace.default_rig_includes is deprecated"},
		},
		{
			name: "all four in stable order",
			cfg: &City{
				Agents: []Agent{{Name: "a"}},
				Packs:  map[string]PackSource{"p": {}},
				Workspace: Workspace{
					Includes:           []string{"./inc"},
					DefaultRigIncludes: []string{"./drig"},
				},
			},
			want: 4,
			contains: []string{
				"[[agent]] tables are deprecated",
				"[packs] is deprecated",
				"workspace.includes is deprecated",
				"workspace.default_rig_includes is deprecated",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectLegacyV1Surfaces(tc.cfg, "city.toml")
			if len(got) != tc.want {
				t.Fatalf("got %d warnings, want %d: %v", len(got), tc.want, got)
			}
			for i, sub := range tc.contains {
				if !strings.Contains(got[i], sub) {
					t.Errorf("warning %d = %q, expected to contain %q", i, got[i], sub)
				}
				if !strings.HasPrefix(got[i], "city.toml: ") {
					t.Errorf("warning %d = %q, expected source prefix %q", i, got[i], "city.toml: ")
				}
			}
		})
	}
}

// warningsExcludingV1Surfaces filters out warnings produced by
// DetectLegacyV1Surfaces. It exists so tests that exercise unrelated
// composition behavior can ignore the loud v1-surface warnings emitted
// by fixtures that still use [[agent]] / [packs] / workspace.includes
// without rewriting the fixtures.
func warningsExcludingV1Surfaces(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, w := range in {
		if IsLegacyV1SurfaceWarning(w) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// TestComposeCleanV2CityNoV1SurfaceWarnings verifies that a clean v2
// city.toml that uses only [imports] does NOT trigger v1-surface
// warnings, even when the imported pack internally uses [[agent]].
// This guards the invariant that DetectLegacyV1Surfaces runs against
// the as-parsed city.toml, before pack expansion merges pack-defined
// agents into root.Agents.
func TestComposeCleanV2CityNoV1SurfaceWarnings(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "clean-v2"
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "clean-v2"
schema = 2

[[agent]]
name = "mayor"
scope = "city"
`)

	_, prov, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	for _, w := range prov.Warnings {
		if IsLegacyV1SurfaceWarning(w) {
			t.Errorf("clean v2 city.toml emitted v1-surface warning: %q", w)
		}
	}
}

func TestLoadWithIncludesSkipsLegacyV1SurfaceWarningsWithoutSchema2Pack(t *testing.T) {
	cases := []struct {
		name     string
		packTOML string
	}{
		{name: "no pack toml"},
		{name: "schema 1 pack", packTOML: `
[pack]
name = "legacy-city"
schema = 1
`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Dirs["/city/legacy-pack"] = true
			fs.Files["/city/legacy-pack/pack.toml"] = []byte(`
[pack]
name = "legacy-pack"
schema = 1
`)
			fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "legacy-city"
includes = ["legacy-pack"]
default_rig_includes = ["default-pack"]

[[agent]]
name = "worker"

[packs.legacy]
source = "legacy-pack"
`)
			if tc.packTOML != "" {
				fs.Files["/city/pack.toml"] = []byte(tc.packTOML)
			}

			_, prov, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			for _, w := range prov.Warnings {
				if IsLegacyV1SurfaceWarning(w) {
					t.Fatalf("schema-1 city emitted v1-surface warning: %q", w)
				}
			}
		})
	}
}

func TestLoadWithIncludesReturnsRootPackReadErrors(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "city"
`)
	fs.Errors["/city/pack.toml"] = os.ErrPermission

	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("LoadWithIncludes succeeded, want root pack.toml read error")
	}
	if !strings.Contains(err.Error(), "loading city pack.toml") {
		t.Fatalf("error = %q, want loading context", err)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("error = %q, want permission error", err)
	}
}

func TestLoadWithIncludesRejectsInlineAgentInSchema2Fragments(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["fragments/legacy.toml"]
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "schema2-city"
schema = 2
`)
	fs.Files["/city/fragments/legacy.toml"] = []byte(`
[[agent]]
name = "fragment-worker"
`)

	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("LoadWithIncludes succeeded, want hard error for schema-2 fragment inline agent")
	}
	for _, want := range []string{
		"PackV1 config surfaces are no longer supported",
		"/city/fragments/legacy.toml:2: unsupported PackV1 [[agent]] table",
		"agents/fragment-worker/agent.toml",
		"drop the `name` key",
		packV1MigrationDocsURL,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
}

func TestLoadWithIncludesRejectsNonAgentLegacyV1SurfacesInSchema2Fragments(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
include = ["fragments/legacy.toml"]
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "schema2-city"
schema = 2
`)
	fs.Files["/city/fragments/legacy.toml"] = []byte(`
[workspace]
includes = ["legacy-pack"]
default_rig_includes = ["default-pack"]

[packs.legacy]
source = "legacy-pack"
`)

	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("LoadWithIncludes succeeded, want hard error for schema-2 fragment legacy surfaces")
	}
	for _, want := range []string{
		"PackV1 config surfaces are no longer supported",
		"/city/fragments/legacy.toml:6: unsupported PackV1 [packs] entries",
		"/city/fragments/legacy.toml:3: unsupported PackV1 workspace.includes",
		"/city/fragments/legacy.toml:4: unsupported PackV1 workspace.default_rig_includes",
		packV1MigrationDocsURL,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
}

func TestLoadWithIncludesRejectsLegacyV1SurfacesInSchema2City(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "schema2-city"
includes = ["legacy-pack"]
default_rig_includes = ["default-pack"]

[[agent]]
name = "worker"

[packs.legacy]
source = "legacy-pack"
`)
	fs.Files["/city/pack.toml"] = []byte(`
[pack]
name = "schema2-city"
schema = 2
`)

	_, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err == nil {
		t.Fatal("LoadWithIncludes succeeded, want hard error for schema-2 city legacy surfaces")
	}
	for _, want := range []string{
		"/city/city.toml:7: unsupported PackV1 [[agent]] table",
		"agents/worker/agent.toml",
		"drop the `name` key",
		"/city/city.toml:10: unsupported PackV1 [packs] entries",
		"/city/city.toml:4: unsupported PackV1 workspace.includes",
		"/city/city.toml:5: unsupported PackV1 workspace.default_rig_includes",
		packV1MigrationDocsURL,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
}

func TestIsLegacyV1SurfaceWarning(t *testing.T) {
	hits := DetectLegacyV1Surfaces(&City{
		Agents: []Agent{{Name: "a"}},
		Packs:  map[string]PackSource{"p": {}},
		Workspace: Workspace{
			Includes:           []string{"./inc"},
			DefaultRigIncludes: []string{"./drig"},
		},
	}, "city.toml")
	if len(hits) != 4 {
		t.Fatalf("len(hits) = %d, want 4", len(hits))
	}
	for _, w := range hits {
		if !IsLegacyV1SurfaceWarning(w) {
			t.Errorf("IsLegacyV1SurfaceWarning(%q) = false, want true", w)
		}
	}
	if IsLegacyV1SurfaceWarning("some unrelated warning") {
		t.Error("IsLegacyV1SurfaceWarning matched unrelated text")
	}
}

func TestDetectLegacyV1Surfaces_PointsAtDoctorWithoutPromisingInPlaceUpgrade(t *testing.T) {
	cfg := &City{
		Agents: []Agent{{Name: "a"}},
		Packs:  map[string]PackSource{"p": {}},
		Workspace: Workspace{
			Includes:           []string{"./inc"},
			DefaultRigIncludes: []string{"./drig"},
		},
	}
	got := DetectLegacyV1Surfaces(cfg, "city.toml")
	wantSurfaces := []string{
		"[[agent]] tables are deprecated",
		"[packs] is deprecated",
		"workspace.includes is deprecated",
		"workspace.default_rig_includes is deprecated",
	}
	for i, w := range got {
		if !strings.Contains(w, wantSurfaces[i]) {
			t.Errorf("warning %d = %q, want surface %q", i, w, wantSurfaces[i])
		}
		if strings.Contains(w, "[packs] is deprecated") {
			if !strings.Contains(w, "Run `gc doctor` to inspect; `gc doctor --fix` migrates entries referenced by legacy workspace include lists, then migrate or remove any remaining [packs] entries manually.") {
				t.Errorf("warning %d = %q, expected [packs] cleanup guidance", i, w)
			}
		} else if !strings.Contains(w, "Run `gc doctor` to inspect; `gc doctor --fix` handles the safe mechanical rewrites available in this wave.") {
			t.Errorf("warning %d = %q, expected gc doctor guidance", i, w)
		}
		if strings.Contains(w, "gc import migrate") {
			t.Errorf("warning %d = %q, should not recommend gc import migrate", i, w)
		}
	}
}

func TestLegacyV1SurfaceErrorAggregatesViolations(t *testing.T) {
	data := []byte(`[workspace]
includes = ["./inc"]
default_rig_includes = ["./drig"]

[[agent]]
name = "a"

[packs.p]
source = "./pack"
`)
	cfg := &City{
		Agents: []Agent{{Name: "a"}},
		Packs:  map[string]PackSource{"p": {}},
		Workspace: Workspace{
			Includes:           []string{"./inc"},
			DefaultRigIncludes: []string{"./drig"},
		},
	}

	err := LegacyV1SurfaceError(cfg, "city.toml", data)
	if err == nil {
		t.Fatal("LegacyV1SurfaceError returned nil, want aggregated error")
	}
	for _, want := range []string{
		"PackV1 config surfaces are no longer supported",
		"city.toml:5: unsupported PackV1 [[agent]] table",
		"agents/a/agent.toml",
		"city.toml:8: unsupported PackV1 [packs] entries",
		"city.toml:2: unsupported PackV1 workspace.includes",
		"city.toml:3: unsupported PackV1 workspace.default_rig_includes",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
	if got := strings.Count(err.Error(), packV1MigrationDocsURL); got != 1 {
		t.Fatalf("error = %v, want one docs pointer, got %d", err, got)
	}
}

func TestIsBuiltinSystemPackInclude(t *testing.T) {
	for _, tt := range []struct {
		entry string
		want  bool
	}{
		{entry: ".gc/system/packs/core", want: true},
		{entry: ".gc/system/packs/bd", want: true},
		{entry: "./.gc/system/packs/core", want: true},
		{entry: " .gc/system/packs/core ", want: true},
		{entry: ".gc/system/packs", want: false},
		{entry: ".gc/system/packs/", want: false},
		{entry: ".gc/system/packs/core/agents", want: false},
		{entry: "packs/gastown", want: false},
		{entry: "", want: false},
	} {
		if got := IsBuiltinSystemPackInclude(tt.entry); got != tt.want {
			t.Errorf("IsBuiltinSystemPackInclude(%q) = %v, want %v", tt.entry, got, tt.want)
		}
	}
}

// TestLegacyV1Surfaces_BuiltinSystemPackIncludesExempt pins the carve-out for
// the canonical builtin includes that gc init writes: they must not trip the
// PackV1 workspace.includes deprecation warning or the Wave 2 hard error.
func TestLegacyV1Surfaces_BuiltinSystemPackIncludesExempt(t *testing.T) {
	builtinOnly := &City{Workspace: Workspace{
		Includes: []string{".gc/system/packs/core", ".gc/system/packs/bd"},
	}}
	if warnings := DetectLegacyV1Surfaces(builtinOnly, "city.toml"); len(warnings) != 0 {
		t.Fatalf("DetectLegacyV1Surfaces = %v, want none for builtin includes", warnings)
	}
	if errs := LegacyV1SurfaceErrors(builtinOnly, "city.toml"); len(errs) != 0 {
		t.Fatalf("LegacyV1SurfaceErrors = %v, want none for builtin includes", errs)
	}

	mixed := &City{Workspace: Workspace{
		Includes: []string{".gc/system/packs/core", "packs/legacy"},
	}}
	if warnings := DetectLegacyV1Surfaces(mixed, "city.toml"); len(warnings) != 1 {
		t.Fatalf("DetectLegacyV1Surfaces = %v, want 1 warning for mixed includes", warnings)
	}
	if errs := LegacyV1SurfaceErrors(mixed, "city.toml"); len(errs) != 1 {
		t.Fatalf("LegacyV1SurfaceErrors = %v, want 1 error for mixed includes", errs)
	}
}

// TestLegacyInlineAgentSurfaceErrors_ActionableMessage verifies that the error
// message for inline [[agent]] tables is actionable: it names the agents,
// explains the migration path, and points at `gc doctor --fix`.
func TestLegacyInlineAgentSurfaceErrors_ActionableMessage(t *testing.T) {
	cases := []struct {
		name     string
		agents   []Agent
		contains []string // each error must contain these substrings
	}{
		{
			name:   "single agent",
			agents: []Agent{{Name: "pilot"}},
			contains: []string{
				"\"pilot\"",
				"agents/pilot/agent.toml",
				"drop the `name` key",
				"directory name becomes the agent name",
				"gc doctor --fix",
			},
		},
		{
			name:   "two agents",
			agents: []Agent{{Name: "mayor"}, {Name: "pilot"}},
			contains: []string{
				"\"mayor\" and \"pilot\"",
				"agents/<name>/agent.toml",
				"drop the `name` key",
				"directory name becomes the agent name",
				"gc doctor --fix",
			},
		},
		{
			name:   "three agents",
			agents: []Agent{{Name: "deacon"}, {Name: "mayor"}, {Name: "pilot"}},
			contains: []string{
				"\"deacon\", \"mayor\", and \"pilot\"",
				"agents/<name>/agent.toml",
				"drop the `name` key",
				"directory name becomes the agent name",
				"gc doctor --fix",
			},
		},
		{
			name:   "agent without name",
			agents: []Agent{{Name: ""}},
			contains: []string{
				"agents/<name>/agent.toml",
				"drop the `name` key",
				"directory name becomes the agent name",
				"gc doctor --fix",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &City{Agents: tc.agents}
			errs := LegacyInlineAgentSurfaceErrors(cfg, "city.toml")
			if len(errs) != 1 {
				t.Fatalf("got %d errors, want 1: %v", len(errs), errs)
			}
			for _, want := range tc.contains {
				if !strings.Contains(errs[0], want) {
					t.Errorf("error = %q, want substring %q", errs[0], want)
				}
			}
		})
	}
}
