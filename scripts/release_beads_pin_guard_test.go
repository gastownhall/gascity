package scripts_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckReleaseBeadsPin verifies that the stable release guard passes only
// when both beads pins are exact releases: the version go.mod requires (linked
// into gc) and deps.env BD_VERSION (the bd a gc install gets).
//
// The guard reads fixtures here and runs on the real pins only in release.yml:
// main pins a release candidate on purpose.
func TestCheckReleaseBeadsPin(t *testing.T) {
	script := filepath.Join(repoRoot(t), "scripts", "check-release-beads-pin.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("check-release-beads-pin.sh not found at %s: %v", script, err)
	}

	goMod := func(require string) string {
		return "module github.com/example/mod\n\ngo 1.22\n\n" + require + "\n"
	}
	single := func(version string) string {
		return goMod("require github.com/steveyegge/beads " + version)
	}
	block := func(line string) string {
		return goMod("require (\n\tgithub.com/example/other v1.0.0\n\t" + line + "\n)")
	}
	depsEnv := func(version string) string {
		return "# BD_VERSION is the installable default.\nDOLT_VERSION=2.1.0\nBD_VERSION=" + version + "\n"
	}

	tests := []struct {
		name    string
		goMod   string
		depsEnv string
		// wantFailure lists the text a refusal must carry; nil means pass.
		wantFailure []string
	}{
		{name: "released_single_line_require", goMod: single("v1.4.2"), depsEnv: depsEnv("v1.4.2")},
		{name: "released_block_require", goMod: block("github.com/steveyegge/beads v1.4.2"), depsEnv: depsEnv("v1.4.2")},
		{name: "released_indirect_require", goMod: block("github.com/steveyegge/beads v1.4.2 // indirect"), depsEnv: depsEnv("v1.4.2")},
		{name: "released_but_unequal", goMod: single("v1.0.4"), depsEnv: depsEnv("v1.0.5")},
		{
			name:  "go_mod_release_candidate",
			goMod: single("v1.5.0-rc.2"), depsEnv: depsEnv("v1.4.2"),
			wantFailure: []string{"go.mod", "v1.5.0-rc.2"},
		},
		{
			name:    "go_mod_pseudo_version",
			goMod:   block("github.com/steveyegge/beads v1.4.3-0.20260611054652-dc0561af28e9"),
			depsEnv: depsEnv("v1.4.2"),

			wantFailure: []string{"go.mod", "v1.4.3-0.20260611054652-dc0561af28e9"},
		},
		{
			name:  "deps_env_release_candidate",
			goMod: single("v1.4.2"), depsEnv: depsEnv("v1.5.0-rc.2"),
			wantFailure: []string{"deps.env", "v1.5.0-rc.2"},
		},
		{
			name:  "go_mod_without_beads_require",
			goMod: block("github.com/steveyegge/beads-extra v1.0.0"), depsEnv: depsEnv("v1.4.2"),
			wantFailure: []string{"go.mod", "missing"},
		},
		{
			name:  "deps_env_without_bd_version",
			goMod: single("v1.4.2"), depsEnv: "DOLT_VERSION=2.1.0\n",
			wantFailure: []string{"deps.env", "missing"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			goModPath := filepath.Join(dir, "go.mod")
			depsEnvPath := filepath.Join(dir, "deps.env")
			for path, content := range map[string]string{goModPath: tt.goMod, depsEnvPath: tt.depsEnv} {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}

			out, err := exec.Command("bash", script, goModPath, depsEnvPath).CombinedOutput()
			if tt.wantFailure == nil {
				if err != nil {
					t.Fatalf("guard refused released pins: %v\n%s", err, out)
				}
				return
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("guard error = %v, want a non-zero exit\n%s", err, out)
			}
			for _, want := range tt.wantFailure {
				if !strings.Contains(string(out), want) {
					t.Errorf("refusal does not mention %q:\n%s", want, out)
				}
			}
		})
	}
}
