package convergence

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func conditionEnvLookup(vars []string) map[string]string {
	lookup := make(map[string]string, len(vars))
	for _, v := range vars {
		if key, value, ok := strings.Cut(v, "="); ok {
			lookup[key] = value
		}
	}
	return lookup
}

// A gate runs with HOME=<city>. The operator's token command (the Beads Cloud
// guide's recipe, which reads $HOME and $BEADS_CLOUD_SCOPES) must still see
// the operator's HOME and scopes when bd runs it with `sh -c` inside the gate
// sandbox (#10101 item 7).
func TestConditionEnvTokenCommandSeesRealHomeAndScopes(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	realHome := filepath.Join(t.TempDir(), "op home")
	if err := os.MkdirAll(filepath.Join(realHome, ".config", "beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realHome, ".config", "beads", "beads-cloud.hdr"), []byte("hdr"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", realHome)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=cat "$HOME/.config/beads/beads-cloud.hdr"; printf ' %s' "$BEADS_CLOUD_SCOPES"`)
	t.Setenv("BEADS_CLOUD_SCOPES", "beads:issues.read")
	t.Setenv("UNREFERENCED_VAR", "x")
	city := t.TempDir()

	vars := ConditionEnv{BeadID: "b", Iteration: 1, CityPath: city}.Environ()
	lookup := conditionEnvLookup(vars)
	if lookup["HOME"] != city {
		t.Fatalf("gate HOME = %q, want the sandbox %q", lookup["HOME"], city)
	}
	if lookup["BEADS_CLOUD_SCOPES"] != "beads:issues.read" {
		t.Fatalf("gate BEADS_CLOUD_SCOPES = %q", lookup["BEADS_CLOUD_SCOPES"])
	}
	if _, ok := lookup["UNREFERENCED_VAR"]; ok {
		t.Fatal("UNREFERENCED_VAR crossed the gate sandbox")
	}

	// Run the command exactly as bd 1.4.0 does, in the gate environment.
	_, command, _ := strings.Cut(lookup["BEADS_HTTP_TOKEN_COMMAND"], "=")
	cmd := exec.Command("sh", "-c", command)
	cmd.Env = vars
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("token command under the gate env failed: %v: %s", err, out)
	}
	if got := string(out); got != "hdr beads:issues.read" {
		t.Fatalf("token command output = %q, want %q", got, "hdr beads:issues.read")
	}
}

// Without a token command the gate env gains nothing.
func TestConditionEnvWithoutTokenCommandUnchanged(t *testing.T) {
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "")
	t.Setenv("BEADS_CLOUD_SCOPES", "beads:issues.read")
	lookup := conditionEnvLookup(ConditionEnv{BeadID: "b", Iteration: 1, CityPath: t.TempDir()}.Environ())
	if _, ok := lookup["BEADS_CLOUD_SCOPES"]; ok {
		t.Fatal("BEADS_CLOUD_SCOPES crossed the gate sandbox without a token command")
	}
	if _, ok := lookup["BEADS_HTTP_TOKEN_COMMAND"]; ok {
		t.Fatal("empty BEADS_HTTP_TOKEN_COMMAND projected")
	}
}

// A command that names no HOME crosses the sandbox exactly as the operator set
// it, while its referenced variables still travel with it.
func TestConditionEnvTokenCommandWithoutHomeIsNotRewritten(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const value = `127.0.0.1=/opt/beads/token-helper --scope "$BEADS_CLOUD_SCOPES"`
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", value)
	t.Setenv("BEADS_CLOUD_SCOPES", "beads:issues.read")
	lookup := conditionEnvLookup(ConditionEnv{BeadID: "b", Iteration: 1, CityPath: t.TempDir()}.Environ())
	if got := lookup["BEADS_HTTP_TOKEN_COMMAND"]; got != value {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = %q, want %q unchanged", got, value)
	}
	if got := lookup["BEADS_CLOUD_SCOPES"]; got != "beads:issues.read" {
		t.Fatalf("BEADS_CLOUD_SCOPES = %q", got)
	}
}
