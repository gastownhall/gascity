package config

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// TestLoadWithIncludesValidatesGitHubRunMonitors pins that LoadWithIncludes,
// the loader every command uses (gc github runs evaluate included), enforces
// the [[github.run_monitor]] rules, so an invalid enrollment fails when the
// config loads and not at the first real incident.
func TestLoadWithIncludesValidatesGitHubRunMonitors(t *testing.T) {
	base := `
[workspace]
name = "test"

[[rigs]]
name = "sample"
path = "/sample"

[[github.run_monitor]]
name = "nightly"
owner = "sample-org"
repo = "sample-repo"
workflow_file = "nightly.yml"
aggregate_job = "Nightly summary"
activated_after = "2026-07-30T00:00:00Z"
rig = "sample"
route = "sample/triage"
`
	second := `
[[github.run_monitor]]
name = "nightly"
owner = "o"
repo = "r"
workflow_file = "w.yml"
aggregate_job = "J"
activated_after = "2026-07-30T00:00:00Z"
rig = "sample"
route = "sample/triage"
`
	cases := []struct {
		name string
		toml string
		want string // substring of the load error; empty means the config must load
	}{
		{"valid", base, ""},
		{"invalid priority", strings.Replace(base, `route = "sample/triage"`, "route = \"sample/triage\"\npriority = \"high\"", 1), `priority "high" must be one of P0, P1, P2, P3, P4`},
		{"missing route", strings.Replace(base, `route = "sample/triage"`, `route = ""`, 1), "route is required"},
		{"undeclared rig", strings.Replace(base, `rig = "sample"`, `rig = "ghost"`, 1), `rig "ghost" is not declared`},
		{"bad activated_after", strings.Replace(base, "2026-07-30T00:00:00Z", "yesterday", 1), "activated_after must be RFC3339"},
		{"negative threshold", strings.Replace(base, `route = "sample/triage"`, "route = \"sample/triage\"\nthreshold = -1", 1), "threshold must be at least 1"},
		{"duplicate name", base + second, "duplicate name also used by github.run_monitor[0]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(tc.toml)
			_, _, err := LoadWithIncludes(fs, "/city/city.toml")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("LoadWithIncludes: %v, want a valid config to load", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("LoadWithIncludes accepted an invalid run monitor, want an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadWithIncludes error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}
