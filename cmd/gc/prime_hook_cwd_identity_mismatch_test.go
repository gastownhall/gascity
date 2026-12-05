package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDoPrimeHookRefusesRolePromptWhenHookCwdIsInAnotherRig reproduces
// ga-m7tltf (#5682): a shared provider daemon hands agent A's GC_* identity to
// agent B's background session, whose hook payload cwd is inside B's rig.
// `gc prime --hook` must not render A's role prompt for a cwd that lies inside
// a different configured rig.
func TestDoPrimeHookRefusesRolePromptWhenHookCwdIsInAnotherRig(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	cityDir := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(cityDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	write("pack.toml", "[pack]\nname = \"prompt-city\"\nschema = 2\n")
	write("city.toml", `
[workspace]
name = "prompt-city"

[[rigs]]
name = "alpha"

[[rigs]]
name = "bravo"
`)
	write(".gc/site.toml", `
workspace_name = "prompt-city"

[[rig]]
name = "alpha"
path = "./rigs/alpha"

[[rig]]
name = "bravo"
path = "./rigs/bravo"
`)
	write("agents/worker/agent.toml", "dir = \"alpha\"\nprompt_template = \"agents/worker/prompt.template.md\"\n")
	write("agents/worker/prompt.template.md", "ALPHA-ROLE-PROMPT for {{ .AgentName }}\n")
	bravoCwd := filepath.Join(cityDir, "rigs", "bravo", "work")
	if err := os.MkdirAll(bravoCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, "rigs", "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Identity A, fully managed.
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_ALIAS", "alpha/worker")
	t.Setenv("GC_AGENT", "alpha/worker")
	t.Setenv("GC_RIG", "alpha")
	t.Setenv("GC_RIG_ROOT", filepath.Join(cityDir, "rigs", "alpha"))
	t.Setenv("GC_SESSION_ID", "co-SANDBOX-A")

	// Hook payload from B's background session: cwd is inside rig bravo.
	payload, err := json.Marshal(map[string]string{"cwd": bravoCwd, "session_id": "bg-B"})
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(append(payload, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	oldPrimeStdin := primeStdin
	primeStdin = func() *os.File { return reader }
	t.Cleanup(func() {
		primeStdin = oldPrimeStdin
		_ = reader.Close()
	})

	var stdout, stderr bytes.Buffer
	code := doPrimeWithHookFormat(nil, &stdout, &stderr, true, "", false)
	if code != 0 {
		t.Fatalf("doPrimeWithHookFormat() = %d, want 0; stderr=%q", code, stderr.String())
	}
	if out := stdout.String(); strings.Contains(out, "ALPHA-ROLE-PROMPT") {
		t.Fatalf("gc prime --hook rendered rig alpha's role prompt for a hook whose cwd %q is inside rig bravo;\n"+
			"the ambient GC_* identity leaked from another agent must not be trusted.\nstdout=%q\nstderr=%q",
			bravoCwd, out, stderr.String())
	}
}
