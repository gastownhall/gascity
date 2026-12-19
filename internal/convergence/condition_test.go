package convergence

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/gchome"
	"github.com/gastownhall/gascity/internal/testutil"
)

func requireConditionEnviron(t *testing.T, env ConditionEnv) []string {
	t.Helper()
	vars, err := env.Environ()
	if err != nil {
		t.Fatalf("Environ(): %v", err)
	}
	return vars
}

func TestConditionEnvEnviron(t *testing.T) {
	t.Setenv("GC_HOME", "/operator/gc-home")

	env := ConditionEnv{
		BeadID:               "bead-123",
		Iteration:            3,
		CityPath:             "/home/test/city",
		WispID:               "wisp-456",
		DocPath:              "/docs/review.md",
		MoleculeDir:          "/home/test/city/.gc/molecules/root-xyz",
		ArtifactDir:          "/tmp/artifacts",
		IterationDurationMs:  1500,
		CumulativeDurationMs: 4500,
		MaxIterations:        10,
		AgentVerdict:         "approve",
		AgentProvider:        "anthropic",
		AgentModel:           "claude-3",
	}

	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	// Required vars.
	checks := map[string]string{
		"PATH":                      conditionPATH(),
		"GC_HOME":                   "/operator/gc-home",
		"BEADS_DIR":                 "/home/test/city/.beads",
		"GC_BEAD_ID":                "bead-123",
		"GC_ITERATION":              "3",
		"GC_CITY":                   "/home/test/city",
		"GC_CITY_PATH":              "/home/test/city",
		"GC_CITY_RUNTIME_DIR":       "/home/test/city/.gc/runtime",
		"GC_WISP_ID":                "wisp-456",
		"GC_DOC_PATH":               "/docs/review.md",
		"GC_MOLECULE_DIR":           "/home/test/city/.gc/molecules/root-xyz",
		"GC_ARTIFACT_DIR":           "/tmp/artifacts",
		"GC_ITERATION_DURATION_MS":  "1500",
		"GC_CUMULATIVE_DURATION_MS": "4500",
		"GC_MAX_ITERATIONS":         "10",
		"GC_AGENT_VERDICT":          "approve",
		"GC_AGENT_PROVIDER":         "anthropic",
		"GC_AGENT_MODEL":            "claude-3",
	}

	for key, want := range checks {
		got, ok := lookup[key]
		if !ok {
			t.Errorf("missing env var %s", key)
			continue
		}
		if got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	// HOME and TMPDIR should be present.
	if _, ok := lookup["HOME"]; !ok {
		t.Error("missing HOME env var")
	}
	if _, ok := lookup["TMPDIR"]; !ok {
		t.Error("missing TMPDIR env var")
	}
}

func TestConditionEnvEnvironAbsolutizesRelativeGCHome(t *testing.T) {
	controllerDir := t.TempDir()
	t.Chdir(controllerDir)
	t.Setenv("GC_HOME", filepath.Join("relative", "gc-home"))

	env := ConditionEnv{CityPath: t.TempDir()}
	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	want := filepath.Join(controllerDir, "relative", "gc-home")
	testutil.AssertSamePath(t, lookup["GC_HOME"], want)
}

func TestConditionEnvEnvironReportsRelativeGCHomeResolutionError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot remove the process working directory on Windows")
	}
	controllerDir := t.TempDir()
	t.Chdir(controllerDir)
	gcHome := filepath.Join("relative", "gc-home")
	t.Setenv("GC_HOME", gcHome)
	if err := os.Remove(controllerDir); err != nil {
		t.Fatalf("remove controller directory: %v", err)
	}
	// The error under test needs a working directory that no longer
	// resolves. Linux reports the removed directory as an error; macOS
	// still resolves it, so a relative GC_HOME resolves there too.
	if resolved, err := filepath.Abs(gcHome); err == nil {
		t.Skipf("%s still resolves relative paths after the working directory is removed (GC_HOME %q resolved to %q), so GC_HOME resolution cannot fail here", runtime.GOOS, gcHome, resolved)
	}

	result := RunCondition(context.Background(), "/script-must-not-run", ConditionEnv{}, time.Second, 0)
	if result.Outcome != GateError {
		t.Fatalf("RunCondition() outcome = %q, want %q", result.Outcome, GateError)
	}
	if !strings.Contains(result.Stderr, "resolve GC_HOME") {
		t.Fatalf("RunCondition() stderr = %q, want GC_HOME resolution context", result.Stderr)
	}
}

// TestRunConditionRelativeGCHomeStableAcrossWorkDir runs a real gate child
// whose working directory differs from the controller's, the shape of
// gastownhall/gascity#4859: a relative GC_HOME must reach the child already
// resolved against the controller cwd, and so must every PATH entry.
func TestRunConditionRelativeGCHomeStableAcrossWorkDir(t *testing.T) {
	controllerDir := t.TempDir()
	t.Chdir(controllerDir)
	t.Setenv("GC_HOME", filepath.Join("relative", "gc-home"))

	cityDir := t.TempDir()
	workDir := filepath.Join(cityDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(cityDir, "print-env.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$GC_HOME\"\nprintf '%s\\n' \"$PATH\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	result := RunCondition(context.Background(), script, ConditionEnv{CityPath: cityDir, WorkDir: workDir}, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want %q (stderr %q)", result.Outcome, GatePass, result.Stderr)
	}
	lines := strings.Split(strings.TrimRight(result.Stdout, "\n"), "\n")
	if len(lines) < 2 {
		t.Fatalf("Stdout = %q, want GC_HOME and PATH lines", result.Stdout)
	}
	testutil.AssertSamePath(t, lines[0], filepath.Join(controllerDir, "relative", "gc-home"))
	for _, entry := range strings.Split(lines[1], ":") {
		if !filepath.IsAbs(entry) {
			t.Errorf("PATH entry %q is relative; PATH = %q", entry, lines[1])
		}
	}
}

func TestConditionGCHomeFallbackIsNotSharedTempDir(t *testing.T) {
	t.Setenv("GC_HOME", "")

	got, err := conditionGCHome()
	if err != nil {
		t.Fatalf("conditionGCHome(): %v", err)
	}
	if got == filepath.Join(os.TempDir(), ".gc") {
		t.Fatalf("conditionGCHome() = %q, must not be the shared world-writable temp home (gastownhall/gascity#3506)", got)
	}
	if want := gchome.ResolveReadOnly().Path(); got != want {
		t.Fatalf("conditionGCHome() = %q, want canonical gchome resolution %q", got, want)
	}
}

func TestConditionEnvEnvironOptionalEmpty(t *testing.T) {
	env := ConditionEnv{
		BeadID:    "bead-789",
		Iteration: 1,
		CityPath:  "/city",
		WispID:    "wisp-abc",
		// ArtifactDir, DocPath, AgentVerdict, AgentProvider, AgentModel all empty.
	}

	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	// Optional vars should be absent when empty. GC_ARTIFACT_DIR is omitted
	// when ArtifactDir is empty, matching GC_MOLECULE_DIR and the sling-time
	// contract (a non-molecule bead gets neither var).
	for _, key := range []string{"GC_DOC_PATH", "GC_AGENT_VERDICT", "GC_AGENT_PROVIDER", "GC_AGENT_MODEL", "GC_MOLECULE_DIR", "GC_ARTIFACT_DIR"} {
		if _, ok := lookup[key]; ok {
			t.Errorf("expected %s to be absent for empty value, but it was present", key)
		}
	}

	// Required vars should still be present.
	if _, ok := lookup["GC_BEAD_ID"]; !ok {
		t.Error("missing GC_BEAD_ID")
	}
	if _, ok := lookup["PATH"]; !ok {
		t.Error("missing PATH")
	}
}

func TestConditionEnvEnvironPreservesIntegrationRealBD(t *testing.T) {
	t.Setenv("GC_INTEGRATION_REAL_BD", "/tmp/test-real-bd")

	env := ConditionEnv{
		BeadID:      "bead-789",
		Iteration:   1,
		CityPath:    "/city",
		WispID:      "wisp-abc",
		ArtifactDir: "/tmp/art",
	}

	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	if got := lookup["GC_INTEGRATION_REAL_BD"]; got != "/tmp/test-real-bd" {
		t.Fatalf("GC_INTEGRATION_REAL_BD = %q, want %q", got, "/tmp/test-real-bd")
	}
}

func TestConditionEnvEnvironUsesStorePathForBeadsDir(t *testing.T) {
	env := ConditionEnv{
		BeadID:    "bead-store",
		Iteration: 1,
		CityPath:  "/city",
		StorePath: "/rig",
	}

	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	if got := lookup["BEADS_DIR"]; got != filepath.Join("/rig", ".beads") {
		t.Fatalf("BEADS_DIR = %q, want rig beads dir", got)
	}
	if got := lookup["GC_STORE_PATH"]; got != "/rig" {
		t.Fatalf("GC_STORE_PATH = %q, want /rig", got)
	}
	if got := lookup["GC_CITY"]; got != "/city" {
		t.Fatalf("GC_CITY = %q, want /city", got)
	}
}

func TestConditionEnvEnvironPreservesDoltConnection(t *testing.T) {
	t.Setenv("BEADS_DOLT_SERVER_PORT", "33061")
	t.Setenv("GC_DOLT_HOST", "127.0.0.1")
	t.Setenv("GC_DOLT_PASSWORD", "secret")

	env := ConditionEnv{
		BeadID:    "bead-dolt",
		Iteration: 1,
		CityPath:  "/city",
	}

	vars := requireConditionEnviron(t, env)
	lookup := make(map[string]string)
	for _, v := range vars {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) == 2 {
			lookup[parts[0]] = parts[1]
		}
	}

	for key, want := range map[string]string{
		"BEADS_DOLT_SERVER_PORT": "33061",
		"GC_DOLT_HOST":           "127.0.0.1",
		"GC_DOLT_PASSWORD":       "secret",
	} {
		if got := lookup[key]; got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestResolveConditionPath(t *testing.T) {
	t.Run("absolute path", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath("/some/city", "/some/city", script)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	t.Run("relative path", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "gates", "check.sh")
		if err := os.MkdirAll(filepath.Join(dir, "gates"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath(dir, dir, "gates/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	t.Run("symlink allowed", func(t *testing.T) {
		dir := t.TempDir()
		realScript := filepath.Join(dir, "real.sh")
		link := filepath.Join(dir, "link.sh")

		if err := os.WriteFile(realScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realScript, link); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath(dir, dir, "link.sh")
		if err != nil {
			t.Fatalf("unexpected error for symlink: %v", err)
		}
		testutil.AssertSamePath(t, got, link)
	})

	t.Run("path traversal rejection", func(t *testing.T) {
		dir := t.TempDir()
		// Create a script outside the city directory.
		parent := filepath.Dir(dir)
		script := filepath.Join(parent, "outside.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Remove(script) }()

		_, err := ResolveConditionPath(dir, dir, "../outside.sh")
		if err == nil {
			t.Fatal("expected error for path traversal, got nil")
		}
		if !strings.Contains(err.Error(), "traversal") {
			t.Errorf("expected path traversal error, got: %v", err)
		}
	})

	t.Run("empty path", func(t *testing.T) {
		_, err := ResolveConditionPath("/some/city", "/some/city", "")
		if err == nil {
			t.Fatal("expected error for empty path, got nil")
		}
	})

	t.Run("nonexistent file", func(t *testing.T) {
		_, err := ResolveConditionPath("/some/city", "/some/city", "/nonexistent/file.sh")
		if err == nil {
			t.Fatal("expected error for nonexistent file, got nil")
		}
	})

	// Pins gastownhall/gascity#2320: a relative path that escapes the base
	// (the rig subtree) upward but stays inside the envelope (the city tree)
	// must resolve successfully. This is the exact case the envelope/base
	// split fixes — and the only one that genuinely distinguishes the new
	// behavior from the old single-arg API. Pre-fix, base and envelope were
	// the same value (the rig), so `../scripts/check.sh` was validated
	// against the rig and the traversal check wrongly rejected it.
	t.Run("rig-scoped: relative path escapes base but stays inside envelope", func(t *testing.T) {
		cityDir := t.TempDir()
		rigDir := filepath.Join(cityDir, "frontend")
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Script lives under the city tree, not under the rig base.
		scriptDir := filepath.Join(cityDir, "scripts")
		if err := os.MkdirAll(scriptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(scriptDir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		// envelope = cityDir (security boundary), base = rigDir (join target).
		// `../scripts/check.sh` climbs out of base into the city tree; it
		// stays inside envelope, so it resolves.
		got, err := ResolveConditionPath(cityDir, rigDir, "../scripts/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	// Pins the security contract: when envelope and base diverge, a
	// relative path that escapes both declared roots must still be rejected.
	t.Run("rig-scoped: traversal outside envelope and base rejected", func(t *testing.T) {
		cityDir := t.TempDir()
		rigDir := filepath.Join(cityDir, "frontend")
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Script lives outside both envelope and base; traversal should reject.
		parent := filepath.Dir(cityDir)
		script := filepath.Join(parent, "outside.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Remove(script) }()

		_, err := ResolveConditionPath(cityDir, rigDir, "../../outside.sh")
		if err == nil {
			t.Fatal("expected traversal rejection, got nil")
		}
		if !strings.Contains(err.Error(), "traversal") {
			t.Errorf("expected path traversal error, got: %v", err)
		}
	})

	// Pins gastownhall/gascity#2354: when the rig store is a sibling of
	// the city (neither a subtree of the other), a relative conditionPath
	// that resolves under `base` must succeed even though it lands
	// outside `envelope`. Passing storePath as `base` is the dispatcher's
	// explicit declaration that storePath is an operator-controlled root
	// (callers are expected to validate base — see
	// internal/dispatch/ralph.go).
	t.Run("sibling layout: relative path under base stays inside base", func(t *testing.T) {
		parent := t.TempDir()
		cityDir := filepath.Join(parent, "city")
		rigDir := filepath.Join(parent, "rig")
		if err := os.MkdirAll(cityDir, 0o755); err != nil {
			t.Fatal(err)
		}
		scriptDir := filepath.Join(rigDir, "assets", "pack", "scripts")
		if err := os.MkdirAll(scriptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(scriptDir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath(cityDir, rigDir, "assets/pack/scripts/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	// Pins the security contract for the sibling layout: a relative path
	// that escapes BOTH envelope and base must still be rejected.
	t.Run("sibling layout: traversal outside both envelope and base rejected", func(t *testing.T) {
		parent := t.TempDir()
		cityDir := filepath.Join(parent, "city")
		rigDir := filepath.Join(parent, "rig")
		if err := os.MkdirAll(cityDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(parent, "evil.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		_, err := ResolveConditionPath(cityDir, rigDir, "../evil.sh")
		if err == nil {
			t.Fatal("expected traversal rejection, got nil")
		}
		if !strings.Contains(err.Error(), "traversal") {
			t.Errorf("expected path traversal error, got: %v", err)
		}
	})

	// Symlink-escape contract: a script that lives under base (so the
	// pre-resolution containment check passes) but points via symlink to
	// a file outside both envelope and base must be rejected by the
	// post-EvalSymlinks containment check. Pre-fix, the lexical check on
	// absPath accepted such a path and the resolved target was returned
	// verbatim. This is the regression test for the symlink half of the
	// gastownhall/gascity#2354 review.
	t.Run("symlink under base targeting outside both roots is rejected", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink semantics differ on Windows")
		}
		parent := t.TempDir()
		cityDir := filepath.Join(parent, "city")
		rigDir := filepath.Join(parent, "rig")
		if err := os.MkdirAll(cityDir, 0o755); err != nil {
			t.Fatal(err)
		}
		scriptDir := filepath.Join(rigDir, "scripts")
		if err := os.MkdirAll(scriptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Real target lives in the common parent, outside both roots.
		outsideScript := filepath.Join(parent, "outside.sh")
		if err := os.WriteFile(outsideScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Symlink under base points to the outside target.
		link := filepath.Join(scriptDir, "check.sh")
		if err := os.Symlink(outsideScript, link); err != nil {
			t.Fatal(err)
		}

		_, err := ResolveConditionPath(cityDir, rigDir, "scripts/check.sh")
		if err == nil {
			t.Fatal("expected symlink-escape rejection, got nil")
		}
		if !strings.Contains(err.Error(), "symlink target outside containment") {
			t.Errorf("expected symlink-escape error, got: %v", err)
		}
	})

	// Empty base falls back to envelope for backward compatibility with
	// callers that have no rig/city distinction to make.
	t.Run("empty base falls back to envelope", func(t *testing.T) {
		dir := t.TempDir()
		scriptDir := filepath.Join(dir, "gates")
		if err := os.MkdirAll(scriptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(scriptDir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath(dir, "", "gates/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	// Pins gastownhall/gascity#2354: when the rig store is a sibling of the
	// city (neither is a subtree of the other), a relative conditionPath that
	// resolves under `base` must succeed even though it lands outside
	// `envelope`. The dispatcher passing storePath as `base` is an explicit
	// declaration that storePath is a legitimate join target; rejecting paths
	// that stay inside it would make sibling layouts unusable.
	t.Run("sibling layout: relative path under base stays inside base", func(t *testing.T) {
		parent := t.TempDir()
		cityDir := filepath.Join(parent, "city")
		rigDir := filepath.Join(parent, "rig")
		if err := os.MkdirAll(cityDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Script lives under the rig (pack assets), at the path that
		// runRalphCheck would synthesize for a pack-shipped check.
		scriptDir := filepath.Join(rigDir, "assets", "pack", "scripts")
		if err := os.MkdirAll(scriptDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(scriptDir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		// envelope = cityDir, base = rigDir (sibling, not a subtree).
		// `assets/pack/scripts/check.sh` joins under base and lands inside
		// base — outside envelope, but base itself is a declared root.
		got, err := ResolveConditionPath(cityDir, rigDir, "assets/pack/scripts/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	// Pins the security contract for the sibling layout: a relative path
	// that escapes BOTH envelope and base must still be rejected. The
	// expansion above only legitimizes paths that stay inside one of the
	// two declared roots.
	t.Run("sibling layout: traversal outside both envelope and base rejected", func(t *testing.T) {
		parent := t.TempDir()
		cityDir := filepath.Join(parent, "city")
		rigDir := filepath.Join(parent, "rig")
		if err := os.MkdirAll(cityDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Script lives in the common parent, outside both city and rig.
		script := filepath.Join(parent, "evil.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		_, err := ResolveConditionPath(cityDir, rigDir, "../evil.sh")
		if err == nil {
			t.Fatal("expected traversal rejection, got nil")
		}
		if !strings.Contains(err.Error(), "traversal") {
			t.Errorf("expected path traversal error, got: %v", err)
		}
	})

	// Pins the canonical-path-at-ingest bug this migration fixes
	// (ga-iawy13.4): a relative envelope (e.g. "." from an
	// as-yet-unresolved city path) combined with a conditionPath that
	// crosses a symlink component makes the current bare
	// EvalSymlinks-without-Abs canonicalization produce an ABSOLUTE
	// resolved target while canonEnvelope/canonBase stay RELATIVE.
	// filepath.Rel(relative, absolute) errors, and containedIn treats any
	// Rel error as "not contained" — so a completely legitimate, safely
	// contained path is falsely rejected as escaping containment. Once
	// canonEnvelope/canonBase are normalized via
	// pathutil.NormalizePathForCompare (which absolutizes first), this
	// must succeed.
	t.Run("relative envelope combined with a symlinked conditionPath segment must not be falsely rejected", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink semantics differ on Windows")
		}
		dir := t.TempDir()
		realDir := filepath.Join(dir, "real")
		if err := os.MkdirAll(realDir, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(realDir, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realDir, filepath.Join(dir, "alias")); err != nil {
			t.Skipf("symlinks not supported: %v", err)
		}

		t.Chdir(dir)

		got, err := ResolveConditionPath(".", "", "alias/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v — envelope/base must be canonicalized to absolute before containment comparison, not left relative", err)
		}
		testutil.AssertSamePath(t, got, script)
	})

	// Pins the darwin half of the same comparison contract: on macOS the
	// system temp root lives under /var (or /tmp), which EvalSymlinks
	// expands to /private/var (or /private/tmp) while
	// pathutil.NormalizePathForCompare collapses it back the other way.
	// canonEnvelope/canonBase therefore carry the collapsed spelling while
	// the post-resolution `resolved` (bare EvalSymlinks) carries the
	// /private spelling — a lexical containment check compares the two
	// conventions and falsely rejects a plainly contained script. The
	// containment check must normalize both sides.
	//
	// This needs the real os.TempDir() root, not an arbitrary directory:
	// the /private alias only exists on the platform temp trees. No symlink
	// is created by the test — the platform's own /var symlink is the
	// trigger.
	t.Run("darwin private temp alias must not falsely reject a contained relative condition path", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("darwin-only: the /private/{tmp,var} alias collapse is a no-op on other platforms")
		}
		root, err := os.MkdirTemp(os.TempDir(), "gc-cond-alias-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })

		scripts := filepath.Join(root, "scripts")
		if err := os.MkdirAll(scripts, 0o755); err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(scripts, "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := ResolveConditionPath(root, "", "scripts/check.sh")
		if err != nil {
			t.Fatalf("unexpected error: %v — post-resolution containment must normalize both operands, not compare a /private-prefixed resolved path against an alias-collapsed envelope", err)
		}
		testutil.AssertSamePath(t, got, script)
	})
}

func TestRunConditionPass(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "pass.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b1",
		CityPath:    dir,
		WispID:      "w1",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GatePass)
	}
	if result.ExitCode == nil || *result.ExitCode != 0 {
		t.Errorf("ExitCode = %v, want 0", result.ExitCode)
	}
	if !strings.Contains(result.Stdout, "ok") {
		t.Errorf("Stdout = %q, want to contain 'ok'", result.Stdout)
	}
	if result.Duration <= 0 {
		t.Error("Duration should be positive")
	}
}

func TestRunConditionFail(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho failing >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b2",
		CityPath:    dir,
		WispID:      "w2",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GateFail {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GateFail)
	}
	if result.ExitCode == nil || *result.ExitCode != 1 {
		t.Errorf("ExitCode = %v, want 1", result.ExitCode)
	}
	if !strings.Contains(result.Stderr, "failing") {
		t.Errorf("Stderr = %q, want to contain 'failing'", result.Stderr)
	}
}

func TestRunConditionRetriesTextFileBusy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not return text-file-busy for executing an open script")
	}

	dir := t.TempDir()
	script := filepath.Join(dir, "busy.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	hold, err := os.OpenFile(script, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = hold.Close()
		close(closed)
	}()
	defer func() {
		_ = hold.Close()
		<-closed
	}()

	result := RunCondition(context.Background(), script, ConditionEnv{CityPath: dir}, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, stderr = %q, want pass after text-file-busy retry", result.Outcome, result.Stderr)
	}
	if strings.TrimSpace(result.Stdout) != "ok" {
		t.Fatalf("Stdout = %q, want ok", result.Stdout)
	}
}

func TestRunConditionUsesWorkDir(t *testing.T) {
	cityDir := t.TempDir()
	workDir := filepath.Join(cityDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "target.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(cityDir, "check-workdir.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\npwd\nprintf '%s\\n' \"$BEADS_DIR\"\ncat target.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b-workdir",
		CityPath:    cityDir,
		WorkDir:     workDir,
		WispID:      "w-workdir",
		ArtifactDir: cityDir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want %q (stderr=%q)", result.Outcome, GatePass, result.Stderr)
	}
	if !strings.Contains(result.Stdout, workDir) {
		t.Errorf("Stdout = %q, want to contain workdir %q", result.Stdout, workDir)
	}
	wantBeadsDir := filepath.Join(cityDir, ".beads")
	if !strings.Contains(result.Stdout, wantBeadsDir) {
		t.Errorf("Stdout = %q, want to contain BEADS_DIR %q", result.Stdout, wantBeadsDir)
	}
	if !strings.Contains(result.Stdout, "ok") {
		t.Errorf("Stdout = %q, want to contain file contents", result.Stdout)
	}
}

// workDirGateFixture writes script outside a fresh work dir and returns a
// ConditionEnv whose WorkDir is that work dir.
func workDirGateFixture(t *testing.T, script string) (string, ConditionEnv) {
	t.Helper()
	cityDir := t.TempDir()
	workDir := filepath.Join(cityDir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(cityDir, "check.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return scriptPath, ConditionEnv{
		BeadID:      "b-workdir",
		CityPath:    cityDir,
		WorkDir:     workDir,
		WispID:      "w-workdir",
		ArtifactDir: cityDir,
	}
}

// workDirChangedNoteFor is the note a failed check gets when env's work dir
// was removed or replaced while it ran.
func workDirChangedNoteFor(env ConditionEnv) string {
	return "gc: check working directory " + env.WorkDir + " was removed or replaced while the check ran"
}

// Regression (#6295): when the close of a check's bead removes its work dir
// while the check runs, the failed check's recorded stderr must say so, so the
// producer can tell a vanished directory from a genuine verdict. The note
// travels in Note, apart from the script's stderr, and joins it only in
// RecordedStderr.
func TestRunConditionNotesWorkDirRemovedDuringRun(t *testing.T) {
	// fill is recorded stderr of e's cut so the note line ends exactly at
	// the cap: the e's, the separator newline, the note, its newline.
	fill := func(note string) string {
		return strings.Repeat("e", MaxOutputBytes-len(note)-2) + "\n" + note + "\n"
	}
	cases := []struct {
		name string
		// script runs as a /bin/sh check inside a fresh work dir.
		script string
		// wantStderr is the script's own captured stderr, exactly.
		wantStderr string
		// wantCaptureTruncated is whether capturing the script's own output
		// already truncated it.
		wantCaptureTruncated bool
		// wantRecorded is the exact recorded stderr for the run's note.
		wantRecorded func(note string) string
		// wantCut is whether recording the note dropped script stderr.
		wantCut bool
	}{
		{
			name:       "removed",
			script:     "rm -rf \"$GC_WORK_DIR\"\necho 'artifact invalid' >&2\nexit 1\n",
			wantStderr: "artifact invalid\n",
			wantRecorded: func(note string) string {
				return "artifact invalid\n" + note + "\n"
			},
		},
		{
			// The replacement is created before the original is removed so
			// it cannot reuse the original's inode.
			name:       "replaced",
			script:     "mkdir \"$GC_WORK_DIR.new\"\nrm -rf \"$GC_WORK_DIR\"\nmv \"$GC_WORK_DIR.new\" \"$GC_WORK_DIR\"\necho 'artifact invalid' >&2\nexit 1\n",
			wantStderr: "artifact invalid\n",
			wantRecorded: func(note string) string {
				return "artifact invalid\n" + note + "\n"
			},
		},
		{
			// Under the cap on its own, so only the note can cut it.
			name:         "stderr below cap",
			script:       "head -c 4000 /dev/zero | tr '\\0' 'e' >&2\nrm -rf \"$GC_WORK_DIR\"\nexit 1\n",
			wantStderr:   strings.Repeat("e", 4000),
			wantRecorded: fill,
			wantCut:      true,
		},
		{
			name:                 "stderr at cap",
			script:               "head -c 8192 /dev/zero | tr '\\0' 'e' >&2\nrm -rf \"$GC_WORK_DIR\"\nexit 1\n",
			wantStderr:           strings.Repeat("e", MaxOutputBytes),
			wantCaptureTruncated: true,
			wantRecorded:         fill,
			wantCut:              true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, env := workDirGateFixture(t, tc.script)
			note := workDirChangedNoteFor(env)
			// The record holds this much of the script's stderr beside the
			// note: the cap less the note, its newline, and a separator.
			if room := MaxOutputBytes - len(note) - 2; tc.wantCut && len(tc.wantStderr) <= room {
				t.Fatalf("fixture: %d bytes of stderr fit beside a %d-byte note, so recording cannot cut", len(tc.wantStderr), len(note))
			}

			result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
			if result.Outcome != GateFail {
				t.Fatalf("Outcome = %q, want %q (stderr=%q)", result.Outcome, GateFail, truncateForLog(result.Stderr))
			}
			if result.ExitCode == nil || *result.ExitCode != 1 {
				t.Fatalf("ExitCode = %v, want 1", result.ExitCode)
			}
			if result.Note != note {
				t.Errorf("Note = %q, want %q", result.Note, note)
			}
			if result.Stderr != tc.wantStderr {
				t.Errorf("Stderr = %q, want the script's own stderr %q", truncateForLog(result.Stderr), truncateForLog(tc.wantStderr))
			}
			if result.Truncated != tc.wantCaptureTruncated {
				t.Errorf("Truncated = %v, want %v", result.Truncated, tc.wantCaptureTruncated)
			}
			recorded, cut := result.RecordedStderr()
			if want := tc.wantRecorded(note); recorded != want {
				t.Errorf("RecordedStderr() = %q, want %q", truncateForLog(recorded), truncateForLog(want))
			}
			if len(recorded) > MaxOutputBytes {
				t.Errorf("len(RecordedStderr()) = %d, want <= %d", len(recorded), MaxOutputBytes)
			}
			if cut != tc.wantCut {
				t.Errorf("RecordedStderr() cut = %v, want %v", cut, tc.wantCut)
			}
			if reason, blind := ClassifyInfraBlind(result); blind {
				t.Errorf("ClassifyInfraBlind() = (%q, true), want the note to leave infra classification unchanged", reason)
			}
		})
	}
}

// The work-dir note must not hide an infrastructure marker from
// ClassifyInfraBlind. A blind read whose stderr fits under the cap on its own,
// with the marker at its tail, still classifies as blind when its work dir
// also vanished; otherwise its attempt-free re-run becomes a semantic failure.
func TestRunConditionWorkDirNoteKeepsInfraMarker(t *testing.T) {
	const marker = "Error 1045: Access denied for user"
	script, env := workDirGateFixture(t,
		"head -c 4000 /dev/zero | tr '\\0' x >&2\necho >&2\necho '"+marker+"' >&2\nrm -rf \"$GC_WORK_DIR\"\nexit 1\n")
	note := workDirChangedNoteFor(env)
	wantStderr := strings.Repeat("x", 4000) + "\n" + marker + "\n"
	// The record holds this much of the script's stderr beside the note; the
	// case means something only when that cannot hold the whole marker.
	if room, markerEnd := MaxOutputBytes-len(note)-2, strings.Index(wantStderr, marker)+len(marker); room >= markerEnd {
		t.Fatalf("fixture: a %d-byte note leaves room for the whole marker, so it cannot displace it", len(note))
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GateFail {
		t.Fatalf("Outcome = %q, want %q (stderr=%q)", result.Outcome, GateFail, truncateForLog(result.Stderr))
	}
	if reason, blind := ClassifyInfraBlind(result); !blind {
		t.Fatalf("ClassifyInfraBlind() = (%q, false), want blind: the work-dir note must not push %q out of the classified stderr (stderr=%q)",
			reason, marker, truncateForLog(result.Stderr))
	}
	if result.Stderr != wantStderr {
		t.Errorf("Stderr = %q, want the script's own stderr %q", truncateForLog(result.Stderr), truncateForLog(wantStderr))
	}
	if result.Note != note {
		t.Errorf("Note = %q, want %q: the vanished work dir is still reported", result.Note, note)
	}
	if recorded, _ := result.RecordedStderr(); !strings.HasSuffix(recorded, "\n"+note+"\n") {
		t.Errorf("RecordedStderr() = %q, want it to end with the note on its own line", truncateForLog(recorded))
	}
}

// The work-dir note is added only to a failed check whose work dir changed:
// an intact work dir, a passing check, and a timed-out check keep the
// script's stderr exactly.
func TestRunConditionNoNoteWhenWorkDirIntact(t *testing.T) {
	cases := []struct {
		name        string
		script      string
		timeout     time.Duration
		wantOutcome string
		wantStderr  string
	}{
		{
			name:        "intact",
			script:      "echo x >&2\nexit 1\n",
			timeout:     5 * time.Second,
			wantOutcome: GateFail,
			wantStderr:  "x\n",
		},
		{
			name:        "removed then pass",
			script:      "rm -rf \"$GC_WORK_DIR\"\necho x >&2\nexit 0\n",
			timeout:     5 * time.Second,
			wantOutcome: GatePass,
			wantStderr:  "x\n",
		},
		{
			name:        "timeout after removal",
			script:      "rm -rf \"$GC_WORK_DIR\"\necho x >&2\nexec sleep 30\n",
			timeout:     500 * time.Millisecond,
			wantOutcome: GateTimeout,
			wantStderr:  "x\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, env := workDirGateFixture(t, tc.script)

			result := RunCondition(context.Background(), script, env, tc.timeout, 0)
			if result.Outcome != tc.wantOutcome {
				t.Fatalf("Outcome = %q, want %q (stderr=%q)", result.Outcome, tc.wantOutcome, result.Stderr)
			}
			if result.Stderr != tc.wantStderr {
				t.Errorf("Stderr = %q, want exactly %q", result.Stderr, tc.wantStderr)
			}
			if result.Note != "" {
				t.Errorf("Note = %q, want empty", result.Note)
			}
			if recorded, cut := result.RecordedStderr(); recorded != tc.wantStderr || cut {
				t.Errorf("RecordedStderr() = (%q, %v), want (%q, false)", recorded, cut, tc.wantStderr)
			}
		})
	}
}

// truncateForLog keeps a failure message readable when stderr is large.
func truncateForLog(s string) string {
	const keep = 200
	if len(s) <= keep {
		return s
	}
	return "..." + s[len(s)-keep:]
}

func TestRunConditionUsesStorePathAsDefaultWorkDir(t *testing.T) {
	cityDir := t.TempDir()
	storeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(storeDir, "target.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(cityDir, "check-store.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\npwd\nprintf '%s\\n' \"$BEADS_DIR\"\ncat target.txt\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:    "b-store",
		CityPath:  cityDir,
		StorePath: storeDir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want %q (stderr=%q)", result.Outcome, GatePass, result.Stderr)
	}
	if !strings.Contains(result.Stdout, storeDir) {
		t.Errorf("Stdout = %q, want to contain store dir %q", result.Stdout, storeDir)
	}
	wantBeadsDir := filepath.Join(storeDir, ".beads")
	if !strings.Contains(result.Stdout, wantBeadsDir) {
		t.Errorf("Stdout = %q, want to contain BEADS_DIR %q", result.Stdout, wantBeadsDir)
	}
	if !strings.Contains(result.Stdout, "ok") {
		t.Errorf("Stdout = %q, want to contain file contents", result.Stdout)
	}
}

func TestConditionPATHUsesResolvedToolDirs(t *testing.T) {
	origPath := os.Getenv("PATH")
	t.Cleanup(func() {
		_ = os.Setenv("PATH", origPath)
	})

	toolDir := t.TempDir()
	for _, name := range []string{"bd", "gc"} {
		path := filepath.Join(toolDir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Setenv("PATH", toolDir+":"+SafePATH); err != nil {
		t.Fatal(err)
	}

	got := conditionPATH()
	if !strings.Contains(":"+got+":", ":"+toolDir+":") {
		t.Fatalf("conditionPATH() = %q, want it to include the resolved tool dir %q", got, toolDir)
	}
	for _, name := range []string{"bd", "gc"} {
		found, ok := firstExecutableOnPATH(got, name)
		if !ok {
			t.Fatalf("resolve %s on %q: not found", name, got)
		}
		resolved, err := filepath.EvalSymlinks(found)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := filepath.EvalSymlinks(filepath.Join(toolDir, name))
		if resolved != want {
			t.Errorf("gate %s resolves to %q, want %q", name, resolved, want)
		}
	}
}

func TestRunConditionTimeout(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b3",
		CityPath:    dir,
		WispID:      "w3",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 100*time.Millisecond, 0)
	if result.Outcome != GateTimeout {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GateTimeout)
	}
	if result.ExitCode != nil {
		t.Errorf("ExitCode = %v, want nil for timeout", result.ExitCode)
	}
}

func TestRunConditionTimeoutRetry(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b3r",
		CityPath:    dir,
		WispID:      "w3r",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 100*time.Millisecond, 2)
	if result.Outcome != GateTimeout {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GateTimeout)
	}
	if result.RetryCount != 2 {
		t.Errorf("RetryCount = %d, want 2", result.RetryCount)
	}
}

func TestRunConditionNotFound(t *testing.T) {
	env := ConditionEnv{
		BeadID:      "b4",
		CityPath:    t.TempDir(),
		WispID:      "w4",
		ArtifactDir: t.TempDir(),
	}

	result := RunCondition(context.Background(), "/nonexistent/script.sh", env, 5*time.Second, 0)
	if result.Outcome != GateError {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GateError)
	}
}

func TestRunConditionOutputCapture(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "output.sh")
	content := "#!/bin/sh\necho stdout-data\necho stderr-data >&2\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b5",
		CityPath:    dir,
		WispID:      "w5",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if !strings.Contains(result.Stdout, "stdout-data") {
		t.Errorf("Stdout = %q, want to contain 'stdout-data'", result.Stdout)
	}
	if !strings.Contains(result.Stderr, "stderr-data") {
		t.Errorf("Stderr = %q, want to contain 'stderr-data'", result.Stderr)
	}
	if result.Truncated {
		t.Error("Truncated should be false for small output")
	}
}

func TestRunConditionOutputTruncation(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "big.sh")

	// Generate output larger than MaxOutputBytes using printf.
	content := "#!/bin/sh\nprintf '%0*d' 5096 0\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b6",
		CityPath:    dir,
		WispID:      "w6",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Errorf("Outcome = %q, want %q", result.Outcome, GatePass)
	}
	if len(result.Stdout) > MaxOutputBytes {
		t.Errorf("Stdout length = %d, should be <= %d", len(result.Stdout), MaxOutputBytes)
	}
	if !result.Truncated {
		t.Error("Truncated should be true for large output")
	}
}

func TestRunConditionParentContextCancelled(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "slow.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "b-parent",
		CityPath:    dir,
		WispID:      "w-parent",
		ArtifactDir: dir,
	}

	// Cancel the parent context immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := RunCondition(ctx, script, env, 5*time.Second, 2)
	// Should get GateError (parent canceled), NOT GateTimeout.
	if result.Outcome != GateError {
		t.Errorf("Outcome = %q, want %q (parent context canceled)", result.Outcome, GateError)
	}
	// Should NOT have retried (parent was already canceled).
	if result.RetryCount != 0 {
		t.Errorf("RetryCount = %d, want 0 (should not retry on parent cancel)", result.RetryCount)
	}
}

func TestRunConditionEnvVarsAvailable(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "envcheck.sh")
	// Script prints specific env vars to stdout.
	content := "#!/bin/sh\necho \"BEAD=$GC_BEAD_ID\"\necho \"ITER=$GC_ITERATION\"\necho \"PATH=$PATH\"\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	env := ConditionEnv{
		BeadID:      "bead-env-test",
		Iteration:   7,
		CityPath:    dir,
		WispID:      "w-env",
		ArtifactDir: dir,
	}

	result := RunCondition(context.Background(), script, env, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want pass; stderr: %s", result.Outcome, result.Stderr)
	}
	if !strings.Contains(result.Stdout, "BEAD=bead-env-test") {
		t.Errorf("expected GC_BEAD_ID in output, got: %s", result.Stdout)
	}
	if !strings.Contains(result.Stdout, "ITER=7") {
		t.Errorf("expected GC_ITERATION in output, got: %s", result.Stdout)
	}
	if !strings.Contains(result.Stdout, "PATH="+conditionPATH()) {
		t.Errorf("expected resolved PATH in output, got: %s", result.Stdout)
	}
}

// TestConditionPATHPinsEachToolWhenDirectoriesHoldCompetingCopies pins the
// live failure. The controller resolved gc from a new install first on its
// PATH and bd from ~/.local/bin, which also held an older gc. conditionPATH
// listed the resolved tools' directories in bd, gc, dolt, jq order, so
// ~/.local/bin came first and the gate's `gc` ran the older copy. Here several
// directories hold competing copies, and every tool must run exactly the binary
// the controller resolved.
func TestConditionPATHPinsEachToolWhenDirectoriesHoldCompetingCopies(t *testing.T) {
	origPath := os.Getenv("PATH")
	t.Cleanup(func() { _ = os.Setenv("PATH", origPath) })
	t.Setenv("GC_HOME", t.TempDir())

	writeTool := func(dir, name, says string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho "+says+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	newDir, localDir, jqDir := t.TempDir(), t.TempDir(), t.TempDir()
	writeTool(newDir, "gc", "gc-new")
	writeTool(localDir, "bd", "bd-local")
	writeTool(localDir, "gc", "gc-older")
	writeTool(localDir, "dolt", "dolt-local")
	writeTool(jqDir, "jq", "jq-usr")
	writeTool(jqDir, "dolt", "dolt-older")
	if err := os.Setenv("PATH", newDir+":"+localDir+":"+jqDir+":"+SafePATH); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"gc": "gc-new", "bd": "bd-local", "dolt": "dolt-local", "jq": "jq-usr"}

	gatePATH := conditionPATH()
	for name, says := range want {
		found, ok := firstExecutableOnPATH(gatePATH, name)
		if !ok {
			t.Fatalf("gate `%s` with PATH=%s: not found", name, gatePATH)
		}
		script, err := os.ReadFile(found)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(strings.TrimPrefix(string(script), "#!/bin/sh\necho ")); got != says {
			t.Errorf("gate `%s` ran %q, want %q (the binary the controller resolved); PATH=%s", name, got, says, gatePATH)
		}
	}
}

// firstExecutableOnPATH resolves name the way a POSIX shell does for a gate
// command: the first executable regular file named name in pathList's
// directory order. Resolving it here, rather than asking a real shell, keeps
// these tests free of subprocesses while proving the same thing: which binary
// a gate's bare command runs.
func firstExecutableOnPATH(pathList, name string) (string, bool) {
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		return candidate, true
	}
	return "", false
}
