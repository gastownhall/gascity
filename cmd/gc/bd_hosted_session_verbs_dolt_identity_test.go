package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestGcBdSessionVerbsOnADoltScopeReachBdUnchanged pins the Dolt-city side of
// the D38 gate in bdHostedSessionDepsForScope (remote is
// scopeSelectsHTTPBackend(scopeRoot)): with the production deps built for a
// Dolt scope, a session's close, `update --claim`, heartbeat and
// `ready --claim` reach bd exactly as typed, and gc itself runs no bd (no
// read, no guarded write). The scope's bd answers
// `show --json --include-dependents --brief-deps` with a full row the session
// holds, so if the gate ever read this scope as http the close would be
// rewritten to the forced, fenced own close and the claim lanes served.
func TestGcBdSessionVerbsOnADoltScopeReachBdUnchanged(t *testing.T) {
	clearInheritedBeadsEnv(t)
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if scopeSelectsHTTPBackend(scope) {
		t.Fatal("the Dolt test scope selects the http backend")
	}

	binDir, stateDir := t.TempDir(), t.TempDir()
	logPath := filepath.Join(binDir, "log")
	bdPath := filepath.Join(binDir, "bd")
	script := strings.NewReplacer("@LOG@", logPath, "@STATE@", stateDir).Replace(hostedPassthroughFakeBd)
	if err := os.WriteFile(bdPath, []byte(script), 0o755); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatal(err)
	}
	for name, value := range map[string]string{"status": "in_progress", "assignee": hostedAgentA} {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GC_SESSION_ID", hostedSessionA)
	t.Setenv("BEADS_ACTOR", hostedAgentA)
	env := append(os.Environ(), "BEADS_ACTOR="+hostedAgentA)

	for _, args := range [][]string{
		{"close", "work-1"},
		{"close", "work-1", "--reason", "Done: shipped"},
		{"update", "work-1", "--claim"},
		{"update", "work-1", "--claim", "--json"},
		{"heartbeat", "work-1"},
		{"ready", "--claim"},
	} {
		typed := append([]string(nil), args...)
		var stdout, stderr bytes.Buffer
		result := bdHostedSessionVerb(args, bdHostedSessionDepsForScope(scope, bdPath, env), &stdout, &stderr)
		if result.served || !reflect.DeepEqual(result.args, typed) {
			t.Fatalf("gc bd %v on a Dolt scope = %+v (stderr %q), want it left to bd as typed", typed, result, stderr.String())
		}
		if stdout.Len() != 0 || stderr.Len() != 0 {
			t.Fatalf("gc bd %v on a Dolt scope wrote stdout %q stderr %q, want nothing", typed, stdout.String(), stderr.String())
		}
		if data, err := os.ReadFile(logPath); err == nil && len(bytes.TrimSpace(data)) != 0 {
			t.Fatalf("gc bd %v on a Dolt scope ran bd itself:\n%s", typed, data)
		}
	}
}
