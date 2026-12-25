package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/bootstrap"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/runtime"
)

func bootstrapPackNameForTest(t *testing.T) string {
	t.Helper()
	const name = "bootstrap-pack"
	prev := append([]bootstrap.Entry(nil), bootstrap.BootstrapPacks...)
	bootstrap.BootstrapPacks = []bootstrap.Entry{{
		Name:   name,
		Source: "github.com/example/" + name,
	}}
	t.Cleanup(func() { bootstrap.BootstrapPacks = prev })
	return name
}

func globalRepoCachePathForTest(gcHome, source, commit string) string {
	return config.GlobalRepoCachePath(gcHome, source, commit)
}

func TestMergeEnvEmptyMaps(t *testing.T) {
	got := mergeEnv(map[string]string{}, map[string]string{})
	if got != nil {
		t.Errorf("mergeEnv(empty, empty) = %v, want nil", got)
	}
}

func TestMergeEnvNilAndValues(t *testing.T) {
	got := mergeEnv(nil, map[string]string{"A": "1"})
	if got["A"] != "1" {
		t.Errorf("mergeEnv[A] = %q, want %q", got["A"], "1")
	}
}

func TestPassthroughEnvIncludesPath(t *testing.T) {
	// PATH is always set in a normal environment.
	got := passthroughEnv()
	if _, ok := got["PATH"]; !ok {
		t.Error("passthroughEnv() missing PATH")
	}
}

func TestPassthroughEnvPicksUpGCBeads(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	got := passthroughEnv()
	if got["GC_BEADS"] != "file" {
		t.Errorf("passthroughEnv()[GC_BEADS] = %q, want %q", got["GC_BEADS"], "file")
	}
}

func TestPassthroughEnvOmitsUnset(t *testing.T) {
	t.Setenv("GC_DOLT", "")
	got := passthroughEnv()
	if _, ok := got["GC_DOLT"]; ok {
		t.Error("passthroughEnv() should omit empty GC_DOLT")
	}
}

// The controller token is GC_-prefixed, so the sweep above would otherwise read
// the controller's real token out of os.Environ() and write it straight back
// over the empty value providerProcessPassthroughEnv() pinned.
//
// Withholding means PRESENT AND EMPTY, not absent: this map is an overlay on an
// environment the session already inherits, so an absent key leaves the
// controller's value showing through from the tmux server env or from
// os.Environ() on the subprocess/ACP paths. The neighboring GC_ key proves the
// exclusion is by exact name — a prefix match would strand the identity anchors
// and the Dolt vars agents need.
func TestPassthroughEnvPinsControllerTokenEmpty(t *testing.T) {
	t.Setenv(convergence.TokenEnvVar, "super-secret-controller-token")
	t.Setenv("GC_BEADS", "file")

	got := passthroughEnv()

	val, ok := got[convergence.TokenEnvVar]
	if !ok {
		t.Errorf("passthroughEnv() omits %s; want present and empty so the session cannot inherit the controller's value", convergence.TokenEnvVar)
	} else if val != "" {
		t.Errorf("passthroughEnv()[%s] = %q, want empty", convergence.TokenEnvVar, val)
	}
	if got["GC_BEADS"] != "file" {
		t.Errorf("passthroughEnv()[GC_BEADS] = %q, want %q (the exclusion must be by exact name)", got["GC_BEADS"], "file")
	}
}

// The demand-spawn keys are GC_-prefixed too, so the sweep would copy a
// controller's own GC_TRIGGER_* (a supervisor started from an agent's pane
// carries that pane's) over the pin and hand every session another
// session's trigger id (gastownhall/gascity#5738).
func TestPassthroughEnvWithholdsInheritedDemandSpawnEnv(t *testing.T) {
	keys := []string{"GC_SPAWN_ORIGIN", "GC_TRIGGER_BEAD_ID", "GC_TRIGGER_WORK_BEAD_ID", "GC_TRIGGER_BEAD_STORE_REF", "GC_TRIGGER_WORK_STORE_REF"}
	for _, key := range keys {
		t.Setenv(key, "ga-foreign")
	}
	t.Setenv("GC_BEADS", "file")

	got := passthroughEnv()

	for _, key := range keys {
		if val, ok := got[key]; !ok || val != "" {
			t.Errorf("passthroughEnv()[%s] = (%q, present=%v), want (\"\", true) so the session cannot inherit the controller's copy", key, val, ok)
		}
	}
	if got["GC_BEADS"] != "file" {
		t.Errorf("passthroughEnv()[GC_BEADS] = %q, want %q (the exclusion must be by exact name)", got["GC_BEADS"], "file")
	}
}

// GC_PROVIDER_FAMILY is GC_-prefixed, so the sweep would copy the
// controller's own value (the pane the process was started from) over the
// pin and hand every agent that pane's CLI family.
func TestPassthroughEnvWithholdsInheritedProviderFamily(t *testing.T) {
	t.Setenv("GC_PROVIDER_FAMILY", "codex")
	t.Setenv("GC_BEADS", "file")

	got := passthroughEnv()

	if val, ok := got["GC_PROVIDER_FAMILY"]; !ok || val != "" {
		t.Errorf("passthroughEnv()[GC_PROVIDER_FAMILY] = (%q, present=%v), want (\"\", true) so the session cannot inherit the controller's copy", val, ok)
	}
	if got["GC_BEADS"] != "file" {
		t.Errorf("passthroughEnv()[GC_BEADS] = %q, want %q (the exclusion must be by exact name)", got["GC_BEADS"], "file")
	}
}

// A provider or agent config env is layered on top of the withheld pin, so
// that session's own family still wins at start.
func TestConfigEnvOverridesWithheldProviderFamily(t *testing.T) {
	t.Setenv("GC_PROVIDER_FAMILY", "codex")

	got := mergeEnv(passthroughEnv(), map[string]string{"GC_PROVIDER_FAMILY": "claude"})

	if got["GC_PROVIDER_FAMILY"] != "claude" {
		t.Errorf("merged GC_PROVIDER_FAMILY = %q, want %q from config env layered over the withheld controller copy", got["GC_PROVIDER_FAMILY"], "claude")
	}
}

// Naming the family in GC_SUPERVISOR_ENV must not put the controller's copy
// back. The opt-in widens non-GC_ vars; it does not unpin a launcher-published
// key the sweep skips.
func TestPassthroughEnvSupervisorEnvOptInCannotUnpinProviderFamily(t *testing.T) {
	t.Setenv("GC_SUPERVISOR_ENV", "GC_PROVIDER_FAMILY")
	t.Setenv("GC_PROVIDER_FAMILY", "codex")

	got := passthroughEnv()

	if val, ok := got["GC_PROVIDER_FAMILY"]; !ok || val != "" {
		t.Errorf("passthroughEnv()[GC_PROVIDER_FAMILY] = (%q, present=%v), want (\"\", true) even when named in GC_SUPERVISOR_ENV", val, ok)
	}
}

// A non-GC_-prefixed var is invisible to agent sessions by default — the
// prefix sweep alone would never forward it, and nothing else short of
// [workspace.env] does either.
func TestPassthroughEnvOmitsNonGCVarWithoutOptIn(t *testing.T) {
	t.Setenv("EXAMPLE_TOOL_HOME", "/opt/example-tool")

	got := passthroughEnv()

	if _, ok := got["EXAMPLE_TOOL_HOME"]; ok {
		t.Error("passthroughEnv() forwarded a non-GC_ var with no GC_SUPERVISOR_ENV opt-in")
	}
}

// Naming a non-GC_ var in GC_SUPERVISOR_ENV is the same opt-in
// supervisorServiceExtraEnv already uses to widen the persisted service-file
// env — this pins that it also reaches the session sweep, so one list opts a
// var into both, rather than needing two lists kept in sync by hand.
func TestPassthroughEnvHonorsSupervisorEnvOptIn(t *testing.T) {
	t.Setenv("GC_SUPERVISOR_ENV", "EXAMPLE_TOOL_HOME")
	t.Setenv("EXAMPLE_TOOL_HOME", "/opt/example-tool")

	got := passthroughEnv()

	if got["EXAMPLE_TOOL_HOME"] != "/opt/example-tool" {
		t.Errorf("passthroughEnv()[EXAMPLE_TOOL_HOME] = %q, want the opted-in value", got["EXAMPLE_TOOL_HOME"])
	}
}

// GC_SUPERVISOR_ENV accepts comma or space separated names (matching
// supervisorServiceExplicitEnvKeys' parser) and an unset value for an opted-in
// key is still omitted, same as the unconditional GC_ sweep.
func TestPassthroughEnvSupervisorEnvOptInCommaSeparatedOmitsUnset(t *testing.T) {
	t.Setenv("GC_SUPERVISOR_ENV", "EXAMPLE_TOOL_HOME,CUSTOM_TOKEN")
	t.Setenv("EXAMPLE_TOOL_HOME", "/opt/example-tool")

	got := passthroughEnv()

	if got["EXAMPLE_TOOL_HOME"] != "/opt/example-tool" {
		t.Errorf("passthroughEnv()[EXAMPLE_TOOL_HOME] = %q, want the opted-in value", got["EXAMPLE_TOOL_HOME"])
	}
	if _, ok := got["CUSTOM_TOKEN"]; ok {
		t.Error("passthroughEnv() should omit an opted-in key that is unset in the environment")
	}
}

// The controller token must stay withheld even if an operator names it in
// GC_SUPERVISOR_ENV, deliberately or by a copy-paste mistake — the opt-in
// widens what a non-GC_ var can reach, not a way around controllerOnlyEnvKeys.
func TestPassthroughEnvSupervisorEnvOptInCannotUnpinControllerToken(t *testing.T) {
	t.Setenv("GC_SUPERVISOR_ENV", convergence.TokenEnvVar)
	t.Setenv(convergence.TokenEnvVar, "super-secret-controller-token")

	got := passthroughEnv()

	if val, ok := got[convergence.TokenEnvVar]; !ok || val != "" {
		t.Errorf("passthroughEnv()[%s] = (%q, present=%v), want (\"\", true) even when named in GC_SUPERVISOR_ENV", convergence.TokenEnvVar, val, ok)
	}
}

func TestComputePoolSessions_NamepoolMaxOneUsesPoolInstance(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "polecat",
				Dir:               "repo",
				MaxActiveSessions: intPtr(1),
				Namepool:          "namepools/mad-max.txt",
				NamepoolNames:     []string{"furiosa"},
			},
		},
	}

	got := computePoolSessions(cfg, "city", "", runtime.NewFake())
	want := startupSessionName("city", "repo/furiosa", cfg.Workspace.SessionTemplate)
	if _, ok := got[want]; !ok {
		t.Fatalf("computePoolSessions missing %q in %v", want, got)
	}
	if len(got) != 1 {
		t.Fatalf("computePoolSessions len = %d, want 1 (%v)", len(got), got)
	}
}

func TestComputePoolSessions_CanonicalSingletonUsesCanonicalSessionName(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "refinery",
				Dir:               "cashmaster",
				MaxActiveSessions: intPtr(1),
				ScaleCheck:        "echo 1",
				DrainTimeout:      "2m",
			},
		},
	}

	got := computePoolSessions(cfg, "city", "", runtime.NewFake())
	want := startupSessionName("city", "cashmaster/refinery", cfg.Workspace.SessionTemplate)
	if _, ok := got[want]; !ok {
		t.Fatalf("computePoolSessions missing %q in %v", want, got)
	}
	if _, ok := got[startupSessionName("city", "cashmaster/refinery-1", cfg.Workspace.SessionTemplate)]; ok {
		t.Fatalf("computePoolSessions registered phantom singleton instance in %v", got)
	}
	if len(got) != 1 {
		t.Fatalf("computePoolSessions len = %d, want 1 (%v)", len(got), got)
	}
}

func TestBuildLifecycleTrackers_CanonicalSingletonUsesCanonicalSessionName(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "refinery",
				Dir:               "cashmaster",
				MaxActiveSessions: intPtr(1),
				ScaleCheck:        "echo 1",
				IdleTimeout:       "5m",
				MaxSessionAge:     "1h",
			},
		},
	}
	canonical := startupSessionName("city", "cashmaster/refinery", cfg.Workspace.SessionTemplate)
	phantom := startupSessionName("city", "cashmaster/refinery-1", cfg.Workspace.SessionTemplate)

	idle, ok := buildIdleTracker(cfg, "city", "", runtime.NewFake()).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.timeouts[canonical]; !ok {
		t.Fatalf("idle tracker missing canonical session %q in %v", canonical, idle.timeouts)
	}
	if _, ok := idle.timeouts[phantom]; ok {
		t.Fatalf("idle tracker registered phantom singleton instance %q in %v", phantom, idle.timeouts)
	}

	maxAge, ok := buildMaxSessionAgeTracker(cfg, "city", runtime.NewFake()).(*memoryMaxSessionAgeTracker)
	if !ok {
		t.Fatalf("buildMaxSessionAgeTracker returned %T, want *memoryMaxSessionAgeTracker", maxAge)
	}
	if _, ok := maxAge.configs[canonical]; !ok {
		t.Fatalf("max-age tracker missing canonical session %q in %v", canonical, maxAge.configs)
	}
	if _, ok := maxAge.configs[phantom]; ok {
		t.Fatalf("max-age tracker registered phantom singleton instance %q in %v", phantom, maxAge.configs)
	}
}

func TestBuildLifecycleTrackers_CanonicalSingletonIncludesLiveStaleSuffix(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "refinery",
				Dir:               "cashmaster",
				MaxActiveSessions: intPtr(1),
				ScaleCheck:        "echo 1",
				IdleTimeout:       "5m",
				MaxSessionAge:     "1h",
			},
		},
	}
	stale := startupSessionName("city", "cashmaster/refinery-1", cfg.Workspace.SessionTemplate)
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), stale, runtime.Config{}); err != nil {
		t.Fatalf("Start(%q): %v", stale, err)
	}

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.timeouts[stale]; !ok {
		t.Fatalf("idle tracker missing live stale singleton suffix %q in %v", stale, idle.timeouts)
	}

	maxAge, ok := buildMaxSessionAgeTracker(cfg, "city", sp).(*memoryMaxSessionAgeTracker)
	if !ok {
		t.Fatalf("buildMaxSessionAgeTracker returned %T, want *memoryMaxSessionAgeTracker", maxAge)
	}
	if _, ok := maxAge.configs[stale]; !ok {
		t.Fatalf("max-age tracker missing live stale singleton suffix %q in %v", stale, maxAge.configs)
	}
}

func TestBuildLifecycleTrackers_CanonicalSingletonNamedSessionOverlayOneKey(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "refinery",
				Dir:               "cashmaster",
				MaxActiveSessions: intPtr(1),
				ScaleCheck:        "echo 1",
				IdleTimeout:       "5m",
				MaxSessionAge:     "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Template: "refinery",
			Dir:      "cashmaster",
		}},
	}
	canonical := startupSessionName("city", "cashmaster/refinery", cfg.Workspace.SessionTemplate)

	idle, ok := buildIdleTracker(cfg, "city", "", runtime.NewFake()).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if len(idle.timeouts) != 1 {
		t.Fatalf("idle tracker registered %d keys, want 1: %v", len(idle.timeouts), idle.timeouts)
	}
	if _, ok := idle.timeouts[canonical]; !ok {
		t.Fatalf("idle tracker missing canonical session %q in %v", canonical, idle.timeouts)
	}

	maxAge, ok := buildMaxSessionAgeTracker(cfg, "city", runtime.NewFake()).(*memoryMaxSessionAgeTracker)
	if !ok {
		t.Fatalf("buildMaxSessionAgeTracker returned %T, want *memoryMaxSessionAgeTracker", maxAge)
	}
	if len(maxAge.configs) != 1 {
		t.Fatalf("max-age tracker registered %d keys, want 1: %v", len(maxAge.configs), maxAge.configs)
	}
	if _, ok := maxAge.configs[canonical]; !ok {
		t.Fatalf("max-age tracker missing canonical session %q in %v", canonical, maxAge.configs)
	}
}

func TestBuildIdleTracker_PoolAgentTemplateFallbackMatchesReconcilerTemplate(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "builder",
				Dir:               "local-core",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(5),
				IdleTimeout:       "1h",
			},
		},
	}
	template := cfg.Agents[0].QualifiedName()
	sessionName := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	startFakeSession(t, sp, sessionName)
	sp.SetActivity(sessionName, now.Add(-90*time.Minute))

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.templateTimeouts[template]; !ok {
		t.Fatalf("idle tracker missing template %q in %v", template, idle.templateTimeouts)
	}
	if !idle.checkIdle(sessionName, template, "", "", sp, now) {
		t.Fatalf("pool session %q did not idle out via template %q", sessionName, template)
	}
}

func TestBuildIdleTracker_NamedOnDemandPoolRegistersNameAndTemplate(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "builder",
				Dir:               "local-core",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(5),
				IdleTimeout:       "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Template: "builder",
			Dir:      "local-core",
		}},
	}
	template := cfg.Agents[0].QualifiedName()
	namedSession := config.NamedSessionRuntimeName("city", cfg.Workspace, template)
	poolSession := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	startFakeSession(t, sp, namedSession)
	startFakeSession(t, sp, poolSession)
	sp.SetActivity(namedSession, now.Add(-90*time.Minute))
	sp.SetActivity(poolSession, now.Add(-90*time.Minute))

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.timeouts[namedSession]; !ok {
		t.Fatalf("idle tracker missing named session %q in %v", namedSession, idle.timeouts)
	}
	if _, ok := idle.templateTimeouts[template]; !ok {
		t.Fatalf("idle tracker missing named pool template %q in %v", template, idle.templateTimeouts)
	}
	if !idle.checkIdle(namedSession, template, "", "", sp, now) {
		t.Fatalf("named session %q did not idle out via per-name timeout", namedSession)
	}
	if !idle.checkIdle(poolSession, template, "", "", sp, now) {
		t.Fatalf("pool session %q did not inherit template idle timeout", poolSession)
	}
}

func TestBuildIdleTracker_NamedAlwaysPoolExemptsNamedOnly(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "builder",
				Dir:               "local-core",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(5),
				IdleTimeout:       "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Template: "builder",
			Dir:      "local-core",
			Mode:     "always",
		}},
	}
	template := cfg.Agents[0].QualifiedName()
	namedSession := config.NamedSessionRuntimeName("city", cfg.Workspace, template)
	poolSession := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	startFakeSession(t, sp, namedSession)
	startFakeSession(t, sp, poolSession)
	sp.SetActivity(namedSession, now.Add(-90*time.Minute))
	sp.SetActivity(poolSession, now.Add(-90*time.Minute))

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.templateTimeouts[template]; !ok {
		t.Fatalf("idle tracker missing named pool template %q in %v", template, idle.templateTimeouts)
	}
	if idle.checkIdle(namedSession, template, "", "", sp, now) {
		t.Fatalf("always named session %q must not inherit template idle timeout", namedSession)
	}
	if !idle.checkIdle(poolSession, template, "", "", sp, now) {
		t.Fatalf("pool session %q did not inherit template idle timeout", poolSession)
	}
}

func TestBuildIdleTracker_AliasAlwaysNamedPoolExemptsAliasOnly(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "builder",
				Dir:               "local-core",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(5),
				IdleTimeout:       "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Name:     "primary",
			Template: "builder",
			Dir:      "local-core",
			Mode:     "always",
		}},
	}
	template := cfg.Agents[0].QualifiedName()
	namedSession := config.NamedSessionRuntimeName("city", cfg.Workspace, cfg.NamedSessions[0].QualifiedName())
	poolSession := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	startFakeSession(t, sp, namedSession)
	startFakeSession(t, sp, poolSession)
	sp.SetActivity(namedSession, now.Add(-90*time.Minute))
	sp.SetActivity(poolSession, now.Add(-90*time.Minute))

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if idle.checkIdle(namedSession, template, "", "", sp, now) {
		t.Fatalf("alias always-named session %q must not inherit template idle timeout", namedSession)
	}
	if !idle.checkIdle(poolSession, template, "", "", sp, now) {
		t.Fatalf("pool session %q did not inherit template idle timeout", poolSession)
	}
}

func TestBuildIdleTracker_NamedAlwaysNoExplicitPoolRegistersTemplateFallback(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:        "builder",
				Dir:         "local-core",
				IdleTimeout: "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Template: "builder",
			Dir:      "local-core",
			Mode:     "always",
		}},
	}
	template := cfg.Agents[0].QualifiedName()
	namedSession := config.NamedSessionRuntimeName("city", cfg.Workspace, template)
	poolSession := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)
	sp := runtime.NewFake()
	startFakeSession(t, sp, namedSession)
	startFakeSession(t, sp, poolSession)
	sp.SetActivity(namedSession, now.Add(-90*time.Minute))
	sp.SetActivity(poolSession, now.Add(-90*time.Minute))

	idle, ok := buildIdleTracker(cfg, "city", "", sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker returned %T, want *memoryIdleTracker", idle)
	}
	if _, ok := idle.templateTimeouts[template]; !ok {
		t.Fatalf("idle tracker missing template %q in %v", template, idle.templateTimeouts)
	}
	if idle.checkIdle(namedSession, template, "", "", sp, now) {
		t.Fatalf("always named session %q must not inherit template idle timeout", namedSession)
	}
	if !idle.checkIdle(poolSession, template, "", "", sp, now) {
		t.Fatalf("pool session %q did not inherit template idle timeout", poolSession)
	}
}

func TestBuildMaxSessionAgeTracker_PoolAgentTemplateFallback(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:              "builder",
				Dir:               "local-core",
				MinActiveSessions: intPtr(0),
				MaxActiveSessions: intPtr(5),
				MaxSessionAge:     "1h",
			},
		},
	}
	template := cfg.Agents[0].QualifiedName()
	sessionName := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)

	maxAge, ok := buildMaxSessionAgeTracker(cfg, "city", runtime.NewFake()).(*memoryMaxSessionAgeTracker)
	if !ok {
		t.Fatalf("buildMaxSessionAgeTracker returned %T, want *memoryMaxSessionAgeTracker", maxAge)
	}
	if _, ok := maxAge.templateConfigs[template]; !ok {
		t.Fatalf("max-age tracker missing template %q in %v", template, maxAge.templateConfigs)
	}
	if !maxAge.shouldRestart(sessionName, template, now.Add(-2*time.Hour), now) {
		t.Fatalf("pool session %q did not max-age restart via template %q", sessionName, template)
	}
}

func TestBuildMaxSessionAgeTracker_NamedAlwaysNoExplicitPoolRegistersTemplateFallback(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		Agents: []config.Agent{
			{
				Name:          "builder",
				Dir:           "local-core",
				MaxSessionAge: "1h",
			},
		},
		NamedSessions: []config.NamedSession{{
			Template: "builder",
			Dir:      "local-core",
			Mode:     "always",
		}},
	}
	template := cfg.Agents[0].QualifiedName()
	namedSession := config.NamedSessionRuntimeName("city", cfg.Workspace, template)
	poolSession := sessionNameFromBeadID("fm-r56l0x")
	now := time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)

	maxAge, ok := buildMaxSessionAgeTracker(cfg, "city", runtime.NewFake()).(*memoryMaxSessionAgeTracker)
	if !ok {
		t.Fatalf("buildMaxSessionAgeTracker returned %T, want *memoryMaxSessionAgeTracker", maxAge)
	}
	if _, ok := maxAge.templateConfigs[template]; !ok {
		t.Fatalf("max-age tracker missing template %q in %v", template, maxAge.templateConfigs)
	}
	if maxAge.shouldRestart(namedSession, template, now.Add(-2*time.Hour), now) {
		t.Fatalf("always named session %q must not inherit template max age", namedSession)
	}
	if !maxAge.shouldRestart(poolSession, template, now.Add(-2*time.Hour), now) {
		t.Fatalf("pool session %q did not max-age restart via template %q", poolSession, template)
	}
}

func TestLifecycleTemplateFallbackKeyMatchesTemplateParamsTemplateName(t *testing.T) {
	agent := config.Agent{
		Name:              "builder",
		Dir:               "local-core",
		MaxActiveSessions: intPtr(5),
	}
	template := lifecycleTemplateFallbackKey(agent)
	if want := agent.QualifiedName(); template != want {
		t.Fatalf("lifecycleTemplateFallbackKey = %q, want %q", template, want)
	}

	poolAgent, qualifiedInstance, _ := poolDesiredRequestIdentity(&agent, 1)
	if got := templateNameFor(poolAgent, qualifiedInstance); got != template {
		t.Fatalf("pool TemplateName = %q, want lifecycle fallback key %q", got, template)
	}
	namedIdentity := "local-core/primary"
	if got := templateNameFor(&agent, namedIdentity); got != template {
		t.Fatalf("named TemplateName = %q, want lifecycle fallback key %q", got, template)
	}
	if got := templateNameFor(&agent, agent.QualifiedName()); got != template {
		t.Fatalf("base TemplateName = %q, want lifecycle fallback key %q", got, template)
	}
}

func TestExemptAlwaysNamedTemplateFallbacksUsesBindingQualifiedRuntimeName(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{},
		NamedSessions: []config.NamedSession{
			{
				Name:     "primary",
				Template: "builder",
				Dir:      "local-core",
				Mode:     "always",
			},
			{
				Name:     "secondary",
				Template: "builder",
				Dir:      "local-core",
				Mode:     "on_demand",
			},
			{
				Name:     "other",
				Template: "reviewer",
				Dir:      "local-core",
				Mode:     "always",
			},
		},
	}
	template := "local-core/builder"
	want := config.NamedSessionRuntimeName("city", cfg.Workspace, "local-core/primary")
	var got []string

	exemptAlwaysNamedTemplateFallbacks(cfg, "city", template, func(sessionName string) {
		got = append(got, sessionName)
	})

	if len(got) != 1 {
		t.Fatalf("exempt callback called %d times, want 1: %v", len(got), got)
	}
	if got[0] != want {
		t.Fatalf("exempted session = %q, want %q", got[0], want)
	}
}

func TestStandaloneBuildAgentsFnWithSessionBeads_UsesRigStoresForAssignedWork(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	handoff, err := rigStore.Create(beads.Bead{
		Title:    "merge me",
		Type:     "task",
		Status:   "open",
		Assignee: "repo/refinery",
	})
	if err != nil {
		t.Fatalf("rigStore.Create: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "repo", Path: t.TempDir()},
		},
	}

	buildFn := standaloneBuildAgentsFnWithSessionBeads("city", "/tmp/city", time.Now().UTC(), io.Discard)
	result := buildFn(cfg, runtime.NewFake(), cityStore, map[string]beads.Store{"repo": rigStore}, nil, nil)
	if len(result.AssignedWorkBeads) != 1 {
		t.Fatalf("AssignedWorkBeads len = %d, want 1 (%#v)", len(result.AssignedWorkBeads), result.AssignedWorkBeads)
	}
	if result.AssignedWorkBeads[0].ID != handoff.ID {
		t.Fatalf("AssignedWorkBeads[0].ID = %q, want %q", result.AssignedWorkBeads[0].ID, handoff.ID)
	}
}

func TestReleaseOrphanedPoolAssignmentsWhenSnapshotsComplete_PartialSkipsCompleteReleases(t *testing.T) {
	store := beads.NewMemStore()
	work, err := store.Create(beads.Bead{
		ID:       "ga-live",
		Title:    "live assigned work from partial snapshot",
		Type:     "task",
		Assignee: "worker-session",
		Metadata: map[string]string{
			"gc.routed_to": "worker",
		},
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark work in_progress: %v", err)
	}
	work.Status = inProgress

	released := releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(
		store,
		beads.SessionStore{Store: store},
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		"",
		nil,
		DesiredStateResult{
			AssignedWorkBeads:  []beads.Bead{work},
			AssignedWorkStores: []beads.Store{store},
			StoreQueryPartial:  true,
		},
		nil,
		nil,
		nil, nil,
	)
	if len(released) != 0 {
		t.Fatalf("released %d work bead(s) from a partial snapshot, want none", len(released))
	}
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work after partial one-shot release: %v", err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-session" {
		t.Fatalf("partial one-shot snapshot released work: status=%q assignee=%q", got.Status, got.Assignee)
	}

	released = releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(
		store,
		beads.SessionStore{Store: store},
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		"",
		nil,
		DesiredStateResult{
			AssignedWorkBeads:   []beads.Bead{work},
			AssignedWorkStores:  []beads.Store{store},
			SessionQueryPartial: true,
		},
		nil,
		nil,
		nil, nil,
	)
	if len(released) != 0 {
		t.Fatalf("released %d work bead(s) from a partial session snapshot, want none", len(released))
	}
	got, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work after partial session snapshot release: %v", err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-session" {
		t.Fatalf("partial session snapshot released work: status=%q assignee=%q", got.Status, got.Assignee)
	}

	released = releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(
		store,
		beads.SessionStore{Store: store},
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		"",
		nil,
		DesiredStateResult{
			AssignedWorkBeads:  []beads.Bead{work},
			AssignedWorkStores: []beads.Store{store},
		},
		nil,
		nil,
		nil, nil,
	)
	if len(released) != 1 {
		t.Fatalf("complete one-shot snapshot released %d work bead(s), want 1", len(released))
	}
	got, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work after complete one-shot release: %v", err)
	}
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("complete one-shot snapshot did not release orphaned work: status=%q assignee=%q", got.Status, got.Assignee)
	}
}

func TestMergeEnvOverrideOrder(t *testing.T) {
	a := map[string]string{"KEY": "first", "A": "a"}
	b := map[string]string{"KEY": "second", "B": "b"}
	got := mergeEnv(a, b)
	if got["KEY"] != "second" {
		t.Errorf("mergeEnv override: KEY = %q, want %q", got["KEY"], "second")
	}
	if got["A"] != "a" {
		t.Errorf("mergeEnv: A = %q, want %q", got["A"], "a")
	}
	if got["B"] != "b" {
		t.Errorf("mergeEnv: B = %q, want %q", got["B"], "b")
	}
}

func TestMergeEnvAllNil(t *testing.T) {
	got := mergeEnv(nil, nil, nil)
	if got != nil {
		t.Errorf("mergeEnv(nil, nil, nil) = %v, want nil", got)
	}
}

func TestPassthroughEnvDoltConnectionVars(t *testing.T) {
	t.Setenv("GC_DOLT_HOST", "dolt.gc.svc.cluster.local")
	t.Setenv("GC_DOLT_PORT", "3307")
	t.Setenv("GC_DOLT_USER", "agent")
	t.Setenv("GC_DOLT_PASSWORD", "s3cret")

	got := passthroughEnv()

	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD"} {
		if _, ok := got[key]; !ok {
			t.Errorf("passthroughEnv() missing %s", key)
		}
	}
	if got["GC_DOLT_HOST"] != "dolt.gc.svc.cluster.local" {
		t.Errorf("GC_DOLT_HOST = %q, want %q", got["GC_DOLT_HOST"], "dolt.gc.svc.cluster.local")
	}
	if got["GC_DOLT_PORT"] != "3307" {
		t.Errorf("GC_DOLT_PORT = %q, want %q", got["GC_DOLT_PORT"], "3307")
	}
}

func TestPassthroughEnvOmitsUnsetDoltVars(t *testing.T) {
	// Ensure the vars are NOT set.
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD"} {
		t.Setenv(key, "")
	}

	got := passthroughEnv()

	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD"} {
		if _, ok := got[key]; ok {
			t.Errorf("passthroughEnv() should omit empty %s", key)
		}
	}
}

func TestPassthroughEnvIncludesClaudeAuthContext(t *testing.T) {
	t.Setenv("HOME", "/tmp/gc-home")
	t.Setenv("USER", "gcuser")
	t.Setenv("LOGNAME", "gcuser")
	t.Setenv("XDG_CONFIG_HOME", "/tmp/gc-home/.config")
	t.Setenv("XDG_STATE_HOME", "/tmp/gc-home/.local/state")
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/gc-home/.claude")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "oauth-token")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-123")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "anth-auth-token")
	t.Setenv("ANTHROPIC_BASE_URL", "https://ollama.com")
	t.Setenv("ANTHROPIC_DEFAULT_HAIKU_MODEL", "kimi-k2.5")
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "kimi-k2.5")
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "kimi-k2.5")
	t.Setenv("CLAUDE_CODE_SUBAGENT_MODEL", "kimi-k2.5")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "auto")
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	t.Setenv("OLLAMA_API_KEY", "ollama-token")

	got := passthroughEnv()

	for key, want := range map[string]string{
		"HOME":                                     "/tmp/gc-home",
		"USER":                                     "gcuser",
		"LOGNAME":                                  "gcuser",
		"XDG_CONFIG_HOME":                          "/tmp/gc-home/.config",
		"XDG_STATE_HOME":                           "/tmp/gc-home/.local/state",
		"CLAUDE_CONFIG_DIR":                        "/tmp/gc-home/.claude",
		"CLAUDE_CODE_OAUTH_TOKEN":                  "oauth-token",
		"ANTHROPIC_API_KEY":                        "sk-ant-123",
		"ANTHROPIC_AUTH_TOKEN":                     "anth-auth-token",
		"ANTHROPIC_BASE_URL":                       "https://ollama.com",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":            "kimi-k2.5",
		"ANTHROPIC_DEFAULT_SONNET_MODEL":           "kimi-k2.5",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":             "kimi-k2.5",
		"CLAUDE_CODE_SUBAGENT_MODEL":               "kimi-k2.5",
		"CLAUDE_CODE_EFFORT_LEVEL":                 "auto",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
		"OLLAMA_API_KEY":                           "ollama-token",
	} {
		if got[key] != want {
			t.Errorf("passthroughEnv()[%s] = %q, want %q", key, got[key], want)
		}
	}
}

func TestPassthroughEnvIncludesProviderCredentialEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-123")
	t.Setenv("OPENAI_API_KEY", "sk-openai-123")
	t.Setenv("OPENAI_BASE_URL", "https://openai.example.test")
	t.Setenv("GEMINI_API_KEY", "gemini-123")
	t.Setenv("GOOGLE_API_KEY", "google-123")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/tmp/google-credentials.json")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gc-project")
	t.Setenv("DEEPSEEK_API_KEY", "ds-123")
	t.Setenv("OLLAMA_HOST", "http://localhost:11434")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIA123")
	t.Setenv("AWS_PAGER", "less")

	got := passthroughEnv()

	for key, want := range map[string]string{
		"ANTHROPIC_API_KEY":              "sk-ant-123",
		"OPENAI_API_KEY":                 "sk-openai-123",
		"OPENAI_BASE_URL":                "https://openai.example.test",
		"GEMINI_API_KEY":                 "gemini-123",
		"GOOGLE_API_KEY":                 "google-123",
		"GOOGLE_APPLICATION_CREDENTIALS": "/tmp/google-credentials.json",
		"GOOGLE_CLOUD_PROJECT":           "gc-project",
		"DEEPSEEK_API_KEY":               "ds-123",
		"OLLAMA_HOST":                    "http://localhost:11434",
		"AWS_ACCESS_KEY_ID":              "AKIA123",
	} {
		if got[key] != want {
			t.Errorf("passthroughEnv()[%s] = %q, want %q", key, got[key], want)
		}
	}
	if _, ok := got["AWS_PAGER"]; ok {
		t.Errorf("passthroughEnv() should not include broad AWS runtime state")
	}
}

func TestPassthroughEnvXDGFallbackFromHOME(t *testing.T) {
	t.Setenv("HOME", "/tmp/gc-home")
	// Explicitly unset XDG vars so fallback logic fires.
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	got := passthroughEnv()

	if got["XDG_CONFIG_HOME"] != "/tmp/gc-home/.config" {
		t.Errorf("XDG_CONFIG_HOME = %q, want %q (fallback from HOME)", got["XDG_CONFIG_HOME"], "/tmp/gc-home/.config")
	}
	if got["XDG_STATE_HOME"] != "/tmp/gc-home/.local/state" {
		t.Errorf("XDG_STATE_HOME = %q, want %q (fallback from HOME)", got["XDG_STATE_HOME"], "/tmp/gc-home/.local/state")
	}
}

func TestPassthroughEnvOmitsEmptyAnthropicVars(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")

	got := passthroughEnv()

	for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if _, ok := got[key]; ok {
			t.Errorf("passthroughEnv() should omit empty %s", key)
		}
	}
}

func TestPassthroughEnvStripsClaudeNesting(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")

	got := passthroughEnv()

	// Should be present but empty so tmux -e overrides the inherited server env.
	if v, ok := got["CLAUDECODE"]; !ok || v != "" {
		t.Errorf("CLAUDECODE = %q (present=%v), want empty string present", v, ok)
	}
	if v, ok := got["CLAUDE_CODE_ENTRYPOINT"]; !ok || v != "" {
		t.Errorf("CLAUDE_CODE_ENTRYPOINT = %q (present=%v), want empty string present", v, ok)
	}
}

func TestPassthroughEnvClearsClaudeNestingUnconditionally(t *testing.T) {
	t.Setenv("CLAUDECODE", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")

	got := passthroughEnv()

	// passthroughEnv always sets these to "" unconditionally so the
	// fingerprint is stable regardless of whether the supervisor or
	// a user shell created the session bead.
	if v, ok := got["CLAUDECODE"]; !ok || v != "" {
		t.Errorf("CLAUDECODE should be present and empty, got ok=%v v=%q", ok, v)
	}
	if v, ok := got["CLAUDE_CODE_ENTRYPOINT"]; !ok || v != "" {
		t.Errorf("CLAUDE_CODE_ENTRYPOINT should be present and empty, got ok=%v v=%q", ok, v)
	}
}

func TestPassthroughEnvStripsCodexSessionContext(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "thread-123")
	t.Setenv("CODEX_CI", "1")

	got := passthroughEnv()

	for _, key := range []string{"CODEX_THREAD_ID", "CODEX_CI"} {
		if v, ok := got[key]; !ok || v != "" {
			t.Errorf("%s should be present and empty, got ok=%v v=%q", key, ok, v)
		}
	}
}

func TestPassthroughEnvLANGFallback(t *testing.T) {
	// When no locale is set (e.g. launchd supervisor), fall back to
	// en_US.UTF-8 so TUI tools render UTF-8 glyphs correctly in managed
	// sessions. Empty LC_* entries clear stale higher-precedence tmux env.
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "")

	got := passthroughEnv()

	if got["LANG"] != "en_US.UTF-8" {
		t.Errorf("LANG = %q, want %q (fallback for launchd)", got["LANG"], "en_US.UTF-8")
	}
	if got["LC_ALL"] != "" {
		t.Errorf("LC_ALL = %q, want empty string to clear stale tmux env", got["LC_ALL"])
	}
	if got["LC_CTYPE"] != "" {
		t.Errorf("LC_CTYPE = %q, want empty string to clear stale tmux env", got["LC_CTYPE"])
	}
}

func TestPassthroughEnvLANGPassthrough(t *testing.T) {
	// When LANG is set, pass it through as-is.
	t.Setenv("LANG", "ja_JP.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "")

	got := passthroughEnv()

	if got["LANG"] != "ja_JP.UTF-8" {
		t.Errorf("LANG = %q, want %q", got["LANG"], "ja_JP.UTF-8")
	}
	if got["LC_ALL"] != "" {
		t.Errorf("LC_ALL = %q, want empty string to clear stale tmux env", got["LC_ALL"])
	}
	if got["LC_CTYPE"] != "" {
		t.Errorf("LC_CTYPE = %q, want empty string to clear stale tmux env", got["LC_CTYPE"])
	}
}

func TestPassthroughEnvLocalePassthrough(t *testing.T) {
	t.Setenv("LANG", "en_GB.UTF-8")
	t.Setenv("LC_ALL", "fr_FR.UTF-8")
	t.Setenv("LC_CTYPE", "ja_JP.UTF-8")

	got := passthroughEnv()

	for key, want := range map[string]string{
		"LANG":     "en_GB.UTF-8",
		"LC_ALL":   "fr_FR.UTF-8",
		"LC_CTYPE": "ja_JP.UTF-8",
	} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
}

func TestPassthroughEnvLCTypeSuppressesLANGFallback(t *testing.T) {
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "ja_JP.UTF-8")

	got := passthroughEnv()

	if _, ok := got["LANG"]; ok {
		t.Errorf("LANG present as %q, want omitted when LC_CTYPE provides locale", got["LANG"])
	}
	if got["LC_ALL"] != "" {
		t.Errorf("LC_ALL = %q, want empty string to clear stale tmux env", got["LC_ALL"])
	}
	if got["LC_CTYPE"] != "ja_JP.UTF-8" {
		t.Errorf("LC_CTYPE = %q, want %q", got["LC_CTYPE"], "ja_JP.UTF-8")
	}
}

func TestStageHookFilesIncludesCanonicalClaudeHook(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	settingsPath := filepath.Join(cityDir, ".gc", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", settingsPath, err)
	}
	if err := os.WriteFile(settingsPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", settingsPath, err)
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)
	for _, entry := range got {
		// City-root-relative hook: no workDir prefix in RelDst.
		if entry.RelDst == path.Join(".gc", "settings.json") {
			if entry.Src != settingsPath {
				t.Fatalf("stageHookFiles() staged %q, want %q", entry.Src, settingsPath)
			}
			// .gc/settings.json must NOT be probed: binary-upgrade rewrites of the
			// managed settings file must not cascade stale-session drains. (ga-zfm)
			if entry.Probed {
				t.Fatal("stageHookFiles() .gc/settings.json must not be marked Probed; content changes are ambient")
			}
			if entry.ContentHash != "" {
				t.Fatal("stageHookFiles() .gc/settings.json must have empty ContentHash when not probed")
			}
			return
		}
	}
	t.Fatal("stageHookFiles() did not stage .gc/settings.json")
}

func TestStageHookFilesFallsBackToLegacyClaudeHook(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	hookPath := filepath.Join(cityDir, "hooks", "claude.json")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", hookPath, err)
	}
	if err := os.WriteFile(hookPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", hookPath, err)
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)
	for _, entry := range got {
		if entry.RelDst == path.Join("hooks", "claude.json") {
			if entry.Src != hookPath {
				t.Fatalf("stageHookFiles() staged %q, want %q", entry.Src, hookPath)
			}
			if !entry.Probed {
				t.Fatal("stageHookFiles() hooks/claude.json not marked Probed")
			}
			if entry.ContentHash == "" {
				t.Fatal("stageHookFiles() hooks/claude.json has empty ContentHash")
			}
			return
		}
	}
	t.Fatal("stageHookFiles() did not stage hooks/claude.json")
}

// TestRuntimeSettingsContentChangeDoesNotCascadeStaleSession is a regression
// test for ga-zfm: a gc binary upgrade rewrites .gc/settings.json, which must
// not produce a different CopyFiles fingerprint for previously-started sessions.
// The fix marks .gc/settings.json as Probed:false so only the path is hashed.
func TestRuntimeSettingsContentChangeDoesNotCascadeStaleSession(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	settingsPath := filepath.Join(cityDir, ".gc", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// Write settings with "v1" content (before binary upgrade).
	if err := os.WriteFile(settingsPath, []byte(`{"hooks":{"v1":true}}`), 0o644); err != nil {
		t.Fatalf("WriteFile v1: %v", err)
	}
	before := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)

	// Simulate binary upgrade: rewrite settings with new embedded defaults.
	if err := os.WriteFile(settingsPath, []byte(`{"hooks":{"v2":true}}`), 0o644); err != nil {
		t.Fatalf("WriteFile v2: %v", err)
	}
	after := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)

	// Locate the settings entry in both results.
	settingsRel := path.Join(".gc", "settings.json")
	find := func(entries []runtime.CopyEntry) runtime.CopyEntry {
		for _, e := range entries {
			if e.RelDst == settingsRel {
				return e
			}
		}
		t.Fatalf("stageHookFiles: .gc/settings.json not staged")
		return runtime.CopyEntry{}
	}
	eBefore := find(before)
	eAfter := find(after)

	// Content hash must be empty (not probed) and must be identical before/after
	// so that CoreFingerprint produces the same hash regardless of file content.
	if eBefore.Probed || eAfter.Probed {
		t.Error(".gc/settings.json must not be marked Probed; content changes are ambient")
	}
	if eBefore.ContentHash != "" || eAfter.ContentHash != "" {
		t.Error(".gc/settings.json ContentHash must be empty when not probed")
	}
	if eBefore.Src != eAfter.Src || eBefore.RelDst != eAfter.RelDst {
		t.Errorf("Src/RelDst changed: before={%q %q} after={%q %q}", eBefore.Src, eBefore.RelDst, eAfter.Src, eAfter.RelDst)
	}
}

func TestStageHookFilesDoesNotStageClaudeSkillsDir(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	skillsDir := filepath.Join(workDir, ".claude", "skills", "plan")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", skillsDir, err)
	}
	skillPath := filepath.Join(skillsDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: plan\n---\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", skillPath, err)
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)
	wantRelDst := path.Join("worker", ".claude", "skills")
	for _, entry := range got {
		if entry.RelDst == wantRelDst {
			t.Fatalf("stageHookFiles() staged %q at %q; want skills drift tracked via FingerprintExtra only", entry.Src, entry.RelDst)
		}
	}
}

func TestStageHookFilesSkipsUnrequestedWorkDirHooks(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	hookPath := filepath.Join(workDir, ".gemini", "settings.json")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", hookPath, err)
	}
	if err := os.WriteFile(hookPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", hookPath, err)
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"claude"}, nil)
	for _, entry := range got {
		if entry.RelDst == path.Join("worker", ".gemini", "settings.json") {
			t.Fatalf("stageHookFiles() staged unrequested hook %q", entry.Src)
		}
	}
}

func TestStageHookFilesIncludesAntigravityHooks(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	hookPath := filepath.Join(workDir, ".agents", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", hookPath, err)
	}
	if err := os.WriteFile(hookPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", hookPath, err)
	}

	// .agents/hooks.json is one of the gc-managed mergeable paths
	// (overlay.IsMergeablePath). It is path-only fingerprinted (Probed: false)
	// exactly when hooks.Install owns it on the tick (installer names the
	// provider); otherwise the tick stages the overlay into it before the
	// fingerprint (#7944) and the content probe is sound, so it stays Probed.
	for _, tc := range []struct {
		name      string
		owned     map[string]bool
		wantProbe bool
	}{
		{name: "installer owns the file", owned: hooks.InstalledWorkDirPaths([]string{"antigravity"}, nil), wantProbe: false},
		{name: "no installer owns the file", owned: nil, wantProbe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stageHookFiles(nil, cityDir, workDir, []string{"antigravity"}, tc.owned)
			for _, entry := range got {
				if entry.RelDst != path.Join("worker", ".agents", "hooks.json") {
					continue
				}
				if entry.Src != hookPath {
					t.Fatalf("stageHookFiles() staged %q, want %q", entry.Src, hookPath)
				}
				if entry.Probed != tc.wantProbe {
					t.Fatalf("stageHookFiles() .agents/hooks.json Probed = %v, want %v", entry.Probed, tc.wantProbe)
				}
				if gotHash := entry.ContentHash != ""; gotHash != tc.wantProbe {
					t.Fatalf("stageHookFiles() .agents/hooks.json ContentHash = %q, want non-empty=%v", entry.ContentHash, tc.wantProbe)
				}
				return
			}
			t.Fatal("stageHookFiles() did not stage Antigravity .agents/hooks.json")
		})
	}
}

func TestStageHookFilesIncludesMimoCodeHooks(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	hookPath := filepath.Join(workDir, ".mimocode", "plugin", "gascity.js")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", hookPath, err)
	}
	if err := os.WriteFile(hookPath, []byte("// plugin"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", hookPath, err)
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"mimocode"}, nil)
	for _, entry := range got {
		if entry.RelDst == path.Join("worker", ".mimocode", "plugin", "gascity.js") {
			if entry.Src != hookPath {
				t.Fatalf("stageHookFiles() staged %q, want %q", entry.Src, hookPath)
			}
			if !entry.Probed {
				t.Fatal("stageHookFiles() .mimocode/plugin/gascity.js not marked Probed")
			}
			if entry.ContentHash == "" {
				t.Fatal("stageHookFiles() .mimocode/plugin/gascity.js has empty ContentHash")
			}
			return
		}
	}
	t.Fatal("stageHookFiles() did not stage MiMo Code .mimocode/plugin/gascity.js")
}

func TestStageHookFilesIncludesKimiHooks(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	workDir := filepath.Join(cityDir, "worker")
	configPath := filepath.Join(workDir, ".kimi", "config.toml")
	scriptPath := filepath.Join(workDir, ".kimi", "hooks", "gascity-session-start.py")
	for _, item := range []string{configPath, scriptPath} {
		if err := os.MkdirAll(filepath.Dir(item), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q): %v", item, err)
		}
		if err := os.WriteFile(item, []byte("hook"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q): %v", item, err)
		}
	}

	got := stageHookFiles(nil, cityDir, workDir, []string{"kimi"}, nil)
	want := map[string]string{
		path.Join("worker", ".kimi", "config.toml"):                       configPath,
		path.Join("worker", ".kimi", "hooks", "gascity-session-start.py"): scriptPath,
	}
	for _, entry := range got {
		wantSrc, ok := want[entry.RelDst]
		if !ok {
			continue
		}
		if entry.Src != wantSrc {
			t.Fatalf("stageHookFiles() staged %q, want %q", entry.Src, wantSrc)
		}
		if !entry.Probed {
			t.Fatalf("stageHookFiles() %s not marked Probed", entry.RelDst)
		}
		if entry.ContentHash == "" {
			t.Fatalf("stageHookFiles() %s has empty ContentHash", entry.RelDst)
		}
		delete(want, entry.RelDst)
	}
	if len(want) > 0 {
		t.Fatalf("stageHookFiles() missing Kimi hook entries: %v", want)
	}
}

func TestResolveTemplateAddsKimiHookConfigArgWhenHooksInstalled(t *testing.T) {
	tests := []struct {
		name           string
		session        string
		optionDefaults map[string]string
		wantCommand    string
	}{
		{
			name:        "tmux without provider option",
			session:     config.SessionTransportTmux,
			wantCommand: "kimi --yolo --no-thinking --config-file .kimi/config.toml",
		},
		{
			name:           "tmux with provider option",
			session:        config.SessionTransportTmux,
			optionDefaults: map[string]string{"model": "kimi-k2-thinking-turbo"},
			wantCommand:    "kimi --yolo --no-thinking --config-file .kimi/config.toml --model kimi-k2-thinking-turbo",
		},
		{
			name:        "acp without provider option",
			session:     config.SessionTransportACP,
			wantCommand: "kimi --yolo --no-thinking --config-file .kimi/config.toml acp",
		},
		{
			name:           "acp with provider option",
			session:        config.SessionTransportACP,
			optionDefaults: map[string]string{"model": "kimi-k2-thinking-turbo"},
			wantCommand:    "kimi --yolo --no-thinking --config-file .kimi/config.toml acp --model kimi-k2-thinking-turbo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityDir := t.TempDir()
			cfgAgent := &config.Agent{
				Name:              "worker",
				Provider:          "kimi",
				InstallAgentHooks: []string{"kimi"},
				Session:           tt.session,
				OptionDefaults:    tt.optionDefaults,
			}
			bp := &agentBuildParams{
				cityName:   "city",
				cityPath:   cityDir,
				workspace:  &config.Workspace{Provider: "kimi"},
				providers:  config.BuiltinProviders(),
				lookPath:   func(name string) (string, error) { return "/bin/" + name, nil },
				fs:         fsys.OSFS{},
				rigs:       []config.Rig{},
				beaconTime: time.Unix(0, 0),
				beadNames:  make(map[string]string),
				stderr:     io.Discard,
			}

			tp, err := resolveTemplate(bp, cfgAgent, "worker", nil)
			if err != nil {
				t.Fatalf("resolveTemplate: %v", err)
			}

			if tp.Command != tt.wantCommand {
				t.Fatalf("Command = %q, want %q", tp.Command, tt.wantCommand)
			}
		})
	}
}

// TestResolveTemplateExpandsDefaultBranchInPreStart pins the pre_start
// carrier end to end through resolveTemplate: the setupCtx literal in
// template_resolve.go must copy DefaultBranch from the path context, or the
// GC_DEFAULT_BRANCH='{{.DefaultBranch}}' handoff the example packs rely on
// silently renders empty. The unit tests on expandSessionSetup and
// sessionSetupContextForAgent cannot catch a dropped field at THIS call site.
func TestResolveTemplateExpandsDefaultBranchInPreStart(t *testing.T) {
	cityDir := t.TempDir()
	rigRoot := filepath.Join(cityDir, "repos", "demo")
	cfgAgent := &config.Agent{
		Name:     "worker",
		Provider: "kimi",
		Dir:      "demo",
		PreStart: []string{`GC_DEFAULT_BRANCH='{{.DefaultBranch}}' setup.sh`},
	}
	bp := &agentBuildParams{
		cityName:   "city",
		cityPath:   cityDir,
		workspace:  &config.Workspace{Provider: "kimi"},
		providers:  config.BuiltinProviders(),
		lookPath:   func(name string) (string, error) { return "/bin/" + name, nil },
		fs:         fsys.OSFS{},
		rigs:       []config.Rig{{Name: "demo", Path: rigRoot, DefaultBranch: "release/v2"}},
		beaconTime: time.Unix(0, 0),
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}

	tp, err := resolveTemplate(bp, cfgAgent, "demo/worker", nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	want := `GC_DEFAULT_BRANCH='release/v2' setup.sh`
	if len(tp.Hints.PreStart) == 0 || tp.Hints.PreStart[0] != want {
		t.Fatalf("Hints.PreStart = %#v, want first entry %q", tp.Hints.PreStart, want)
	}
}

func TestConfiguredRigNameMatchesRigByPathWithoutCreatingDirs(t *testing.T) {
	cityPath := t.TempDir()
	rigRoot := filepath.Join(cityPath, "repos", "demo")
	agentDir := filepath.Join("repos", "demo")
	agent := &config.Agent{Name: "witness", Dir: agentDir}
	rigs := []config.Rig{{Name: "demo", Path: rigRoot}}

	got := configuredRigName(cityPath, agent, rigs)
	if got != "demo" {
		t.Fatalf("configuredRigName() = %q, want demo", got)
	}
	if _, err := os.Stat(filepath.Join(cityPath, agentDir)); !os.IsNotExist(err) {
		t.Fatalf("configuredRigName() created %q as a side effect", filepath.Join(cityPath, agentDir))
	}
}

func TestConfiguredRigNameUnmatchedPathReturnsEmpty(t *testing.T) {
	cityPath := t.TempDir()
	agent := &config.Agent{Name: "witness", Dir: filepath.Join("repos", "other")}
	rigs := []config.Rig{{Name: "demo", Path: filepath.Join(cityPath, "repos", "demo")}}

	if got := configuredRigName(cityPath, agent, rigs); got != "" {
		t.Fatalf("configuredRigName() = %q, want empty", got)
	}
}

// TestBuildFingerprintExtra_StableAcrossBaseAndInstance is a regression test
// for the config-drift oscillation that was reaping live pool and named
// sessions "minutes into work". Different code paths in buildDesiredState
// resolve the same session bead with either the BASE agent
// (cfgAgent, QualifiedName = "rig/pool") or a deepCopied INSTANCE agent
// (QualifiedName = "rig/pool-1"). Those two shapes must produce the same
// FingerprintExtra or the reconciler's CoreFingerprint flips every tick
// and drains every live pool session with close_reason=stale-session.
//
// The fix drops pool.check from FingerprintExtra — it's a runtime probe for
// demand, not a behavioral-identity field, and it was the only piece that
// carried the agent's QualifiedName into the fingerprint. pool.min,
// pool.max, depends_on, wake_mode remain.
func TestBuildFingerprintExtra_StableAcrossBaseAndInstance(t *testing.T) {
	baseAgent := &config.Agent{
		Name:              "opus",
		Dir:               "gascity",
		MinActiveSessions: intPtr(0),
		MaxActiveSessions: nil, // unlimited
	}
	instanceAgent := deepCopyAgent(baseAgent, "opus-1", "gascity")

	baseExtra := buildFingerprintExtra(baseAgent)
	instExtra := buildFingerprintExtra(&instanceAgent)

	if len(baseExtra) != len(instExtra) {
		t.Fatalf("buildFingerprintExtra size differs base=%d instance=%d (base=%v instance=%v)",
			len(baseExtra), len(instExtra), baseExtra, instExtra)
	}
	for k, bv := range baseExtra {
		iv, ok := instExtra[k]
		if !ok {
			t.Fatalf("instance fpExtra missing key %q (base=%q)", k, bv)
		}
		if bv != iv {
			t.Fatalf("fpExtra[%q] differs: base=%q instance=%q — this drives the reconciler's CoreFingerprint to oscillate between ticks and drains every live pool/named session", k, bv, iv)
		}
	}
	// pool.check must NOT be present — it bakes QualifiedName which differs
	// between base and instance agents and is the drift source.
	if _, has := baseExtra["pool.check"]; has {
		t.Fatalf("buildFingerprintExtra must not include pool.check (it bakes QualifiedName and differs across base/instance forms): %v", baseExtra)
	}
}

// TestResolveTemplateFPExtra_StableAcrossBaseAndInstance asserts the FULL
// FPExtra (including skill entries merged inside resolveTemplate) matches
// byte-for-byte between the base agent and its deepCopied instance. This
// covers the drift pattern where two buildDesiredState code paths produce
// different tp.FPExtra for the same logical session bead, causing the
// reconciler's CoreFingerprint to oscillate and drain live sessions. The
// plain buildFingerprintExtra test above catches the pool/wake_mode half;
// this one catches the skills-merge half.
func TestResolveTemplateFPExtra_StableAcrossBaseAndInstance(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"fp-test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sharedCat, err := materialize.LoadCityCatalog(filepath.Join(cityPath, "skills"))
	if err != nil {
		t.Fatal(err)
	}

	makeParams := func() *agentBuildParams {
		return &agentBuildParams{
			cityName:  "city",
			cityPath:  cityPath,
			workspace: &config.Workspace{Provider: "claude"},
			providers: map[string]config.ProviderSpec{
				"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)},
			},
			lookPath:        func(string) (string, error) { return "/bin/echo", nil },
			fs:              fsys.OSFS{},
			rigs:            []config.Rig{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			skillCatalog:    &sharedCat,
			sessionProvider: "tmux",
		}
	}

	baseAgent := &config.Agent{
		Name:              "claude",
		Scope:             "city",
		Provider:          "claude",
		MaxActiveSessions: intPtr(1),
		WakeMode:          "fresh",
	}
	instanceAgent := deepCopyAgent(baseAgent, "claude-1", baseAgent.Dir)

	tpBase, err := resolveTemplate(makeParams(), baseAgent, baseAgent.QualifiedName(), buildFingerprintExtra(baseAgent))
	if err != nil {
		t.Fatalf("resolveTemplate(base): %v", err)
	}
	tpInst, err := resolveTemplate(makeParams(), &instanceAgent, instanceAgent.QualifiedName(), buildFingerprintExtra(&instanceAgent))
	if err != nil {
		t.Fatalf("resolveTemplate(instance): %v", err)
	}

	if len(tpBase.FPExtra) != len(tpInst.FPExtra) {
		t.Fatalf("FPExtra size differs base=%d instance=%d (base=%v instance=%v)",
			len(tpBase.FPExtra), len(tpInst.FPExtra), tpBase.FPExtra, tpInst.FPExtra)
	}
	for k, bv := range tpBase.FPExtra {
		iv, ok := tpInst.FPExtra[k]
		if !ok {
			t.Fatalf("instance FPExtra missing key %q (base=%q)", k, bv)
		}
		if bv != iv {
			t.Fatalf("FPExtra[%q] differs: base=%q instance=%q — reconciler CoreFingerprint will oscillate and drain live sessions", k, bv, iv)
		}
	}
}

// TestAgentBuildParams_FPExtraStableAcrossCatalogTransients is an
// integration test that reproduces the observed "FPExtra: map[] (len=0)"
// drift end-to-end: tick N loads the skill catalog successfully → a
// session is started with `skills:*` entries in FPExtra → tick N+1's
// catalog discovery fails from a transient filesystem error → without
// the cache, FPExtra drops skills and the CoreFingerprint flips. Asserts
// that newAgentBuildParams' last-good cache keeps params.skillCatalog
// populated so resolveTemplate produces a byte-identical FPExtra on both
// ticks.
func TestAgentBuildParams_FPExtraStableAcrossCatalogTransients(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"fp-test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillsRoot := filepath.Join(cityPath, "skills")
	skillDir := filepath.Join(skillsRoot, "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyImportRoot := filepath.Join(cityPath, "empty-import")
	emptyImportLink := filepath.Join(cityPath, "empty-import-link")
	if err := os.MkdirAll(emptyImportRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, emptyImportRoot, emptyImportLink)

	cfgGood := &config.City{
		Workspace:     config.Workspace{Provider: "claude"},
		PackSkillsDir: skillsRoot,
		PackSkills: []config.DiscoveredSkillCatalog{{
			SourceDir:   emptyImportLink,
			BindingName: "transient",
			PackName:    "helper",
		}},
		Providers: map[string]config.ProviderSpec{
			"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)},
		},
		Session: config.SessionConfig{Provider: "tmux"},
	}

	agent := &config.Agent{
		Name:              "claude",
		Dir:               "gascity",
		Scope:             "rig",
		Provider:          "claude",
		MaxActiveSessions: intPtr(6),
	}

	// Tick N: catalog loads fully.
	bpGood := newAgentBuildParams("city", cityPath, cfgGood, nil, time.Unix(0, 0), nil, io.Discard)
	bpGood.lookPath = func(string) (string, error) { return "/bin/echo", nil }
	tpN, err := resolveTemplate(bpGood, agent, agent.QualifiedName(), buildFingerprintExtra(agent))
	if err != nil {
		t.Fatalf("tickN resolveTemplate: %v", err)
	}
	if _, has := tpN.FPExtra["skills:plan"]; !has {
		t.Fatalf("tickN FPExtra missing skills:plan (%+v)", tpN.FPExtra)
	}

	// Tick N+1: catalog discovery fails from a transient filesystem error.
	// The cache must kick in.
	replaceWithSelfSymlink(t, emptyImportLink)
	bpDegraded := newAgentBuildParams("city", cityPath, cfgGood, nil, time.Unix(0, 0), nil, io.Discard)
	bpDegraded.lookPath = func(string) (string, error) { return "/bin/echo", nil }
	tpN1, err := resolveTemplate(bpDegraded, agent, agent.QualifiedName(), buildFingerprintExtra(agent))
	if err != nil {
		t.Fatalf("tickN+1 resolveTemplate: %v", err)
	}
	if len(tpN.FPExtra) != len(tpN1.FPExtra) {
		t.Fatalf("FPExtra size differs across catalog-transient ticks: tickN=%d tickN+1=%d (tickN=%v tickN+1=%v) — config-drift drain-storm reproducer",
			len(tpN.FPExtra), len(tpN1.FPExtra), tpN.FPExtra, tpN1.FPExtra)
	}
	for k, bv := range tpN.FPExtra {
		iv, ok := tpN1.FPExtra[k]
		if !ok {
			t.Errorf("FPExtra key %q present on tickN but dropped on tickN+1 (base=%q)", k, bv)
			continue
		}
		if bv != iv {
			t.Errorf("FPExtra[%q] differs across ticks: tickN=%q tickN+1=%q", k, bv, iv)
		}
	}
}

// TestNewAgentBuildParams_CachesLastGoodCatalog verifies that a
// transient LoadCityCatalog failure reuses the most recently cached
// catalog so FingerprintExtra stays stable. The production drift was
// reproduced as: tick N loads catalog successfully → session starts
// with skills:* entries → tick N+1 load fails → skillCatalog=nil →
// FPExtra drops skills → CoreFingerprint flips → every live session
// drains in config-drift. The fix is a process-level last-good cache.
func TestNewAgentBuildParams_CachesLastGoodCatalog(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"fp-test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillsRoot := filepath.Join(cityPath, "skills")
	skillDir := filepath.Join(skillsRoot, "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyImportRoot := filepath.Join(cityPath, "empty-import")
	emptyImportLink := filepath.Join(cityPath, "empty-import-link")
	if err := os.MkdirAll(emptyImportRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, emptyImportRoot, emptyImportLink)

	cfgGood := &config.City{
		PackSkillsDir: skillsRoot,
		PackSkills: []config.DiscoveredSkillCatalog{{
			SourceDir:   emptyImportLink,
			BindingName: "transient",
			PackName:    "helper",
		}},
	}
	// First call: real load succeeds and caches the catalog.
	bpGood := newAgentBuildParams("city", cityPath, cfgGood, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil {
		t.Fatalf("baseline: skillCatalog is nil despite successful load")
	}
	baselineEntries := len(bpGood.skillCatalog.Entries)
	if baselineEntries == 0 {
		t.Fatalf("baseline: expected >=1 skill entry, got 0 (catalog=%+v)", bpGood.skillCatalog)
	}

	// Second call: the same catalog root now fails to stat, simulating a
	// transient filesystem error. The cache must kick in and restore the
	// catalog so FingerprintExtra stays byte-identical across ticks.
	replaceWithSelfSymlink(t, emptyImportLink)
	bpDegraded := newAgentBuildParams("city", cityPath, cfgGood, nil, time.Unix(0, 0), nil, io.Discard)
	if bpDegraded.skillCatalog == nil {
		t.Fatalf("cache miss: skillCatalog is nil after LoadCityCatalog failure — the last-good catalog cache is not kicking in; this is the config-drift drain-storm reproducer")
	}
	if got := len(bpDegraded.skillCatalog.Entries); got != baselineEntries {
		t.Errorf("cache mismatch: degraded-tick catalog has %d entries, want %d (baseline)", got, baselineEntries)
	}
}

func TestNewAgentBuildParams_SharedCatalogErrorReusesLastGoodCatalogAcrossRepeatedFailures(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	importRoot := filepath.Join(cityPath, "imports", "helper")
	importSkills := filepath.Join(importRoot, "skills")
	importLink := filepath.Join(cityPath, "imports", "helper-link")
	writeCatalogFile(t, importSkills, "plan/SKILL.md", "helper skill")
	symlinkOrSkip(t, importSkills, importLink)

	cfg := &config.City{
		PackSkills: []config.DiscoveredSkillCatalog{{
			SourceDir:   importLink,
			BindingName: "helper",
			PackName:    "helper",
		}},
	}
	bpGood := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil || len(bpGood.skillCatalog.Entries) == 0 {
		t.Fatalf("baseline: expected non-empty imported catalog, got %+v", bpGood.skillCatalog)
	}

	replaceWithSelfSymlink(t, importLink)
	bpGrace := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGrace.skillCatalog == nil || len(bpGrace.skillCatalog.Entries) == 0 {
		t.Fatalf("first repeated root failure should reuse cached catalog, got %+v", bpGrace.skillCatalog)
	}

	bpRepeated := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpRepeated.skillCatalog == nil || len(bpRepeated.skillCatalog.Entries) == 0 {
		t.Fatalf("second repeated root failure should still reuse cached catalog, got %+v", bpRepeated.skillCatalog)
	}
}

func TestNewAgentBuildParams_EmptyCatalogClearsLastGoodCatalog(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{PackSkillsDir: filepath.Join(cityPath, "skills")}
	bpGood := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil || len(bpGood.skillCatalog.Entries) == 0 {
		t.Fatalf("baseline: expected non-empty catalog, got %+v", bpGood.skillCatalog)
	}

	if err := os.RemoveAll(skillDir); err != nil {
		t.Fatal(err)
	}
	bpEmpty := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpEmpty.skillCatalog == nil {
		t.Fatal("empty successful catalog should be represented as an empty catalog, not nil")
	}
	if got := len(bpEmpty.skillCatalog.Entries); got != 0 {
		t.Fatalf("empty successful catalog reused stale cache with %d entries", got)
	}
}

func TestNewAgentBuildParams_EmptyBootstrapCatalogReusesLastGoodCatalogOnceThenClears(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	bootstrapName := bootstrapPackNameForTest(t)
	source := "github.com/example/" + bootstrapName
	commit := bootstrapName + "-commit"
	cacheDir := globalRepoCachePathForTest(gcHome, source, commit)
	writeCatalogFile(t, cacheDir, "skills/"+bootstrapName+"-sample/SKILL.md", "bootstrap skill")
	implicitPath := filepath.Join(gcHome, "implicit-import.toml")
	implicit := "schema = 1\n\n[imports.\"" + bootstrapName + "\"]\nsource = \"" + source + "\"\nversion = \"0.1.0\"\ncommit = \"" + commit + "\"\n"
	if err := os.WriteFile(implicitPath, []byte(implicit), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{}
	bpGood := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil || len(bpGood.skillCatalog.Entries) == 0 {
		t.Fatalf("baseline: expected non-empty bootstrap-backed catalog, got %+v", bpGood.skillCatalog)
	}

	if err := os.RemoveAll(filepath.Join(cacheDir, "skills")); err != nil {
		t.Fatal(err)
	}
	bpEmpty := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpEmpty.skillCatalog == nil {
		t.Fatal("missing bootstrap skills dir should reuse cached catalog, got nil")
	}
	if got := len(bpEmpty.skillCatalog.Entries); got != len(bpGood.skillCatalog.Entries) {
		t.Fatalf("bootstrap empty-success should reuse cached catalog: got %d entries want %d", got, len(bpGood.skillCatalog.Entries))
	}

	bpCleared := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpCleared.skillCatalog == nil {
		t.Fatal("second bootstrap empty-success should clear to an empty catalog, not nil")
	}
	if got := len(bpCleared.skillCatalog.Entries); got != 0 {
		t.Fatalf("second bootstrap empty-success should clear stale cache: got %d entries", got)
	}
}

func TestNewAgentBuildParams_ImplicitImportReadFailureReusesLastGoodCatalog(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	bootstrapName := bootstrapPackNameForTest(t)
	source := "github.com/example/" + bootstrapName
	commit := bootstrapName + "-commit"
	cacheDir := globalRepoCachePathForTest(gcHome, source, commit)
	writeCatalogFile(t, cacheDir, "skills/"+bootstrapName+"-sample/SKILL.md", "bootstrap skill")
	implicitPath := filepath.Join(gcHome, "implicit-import.toml")
	implicit := "schema = 1\n\n[imports.\"" + bootstrapName + "\"]\nsource = \"" + source + "\"\nversion = \"0.1.0\"\ncommit = \"" + commit + "\"\n"
	if err := os.WriteFile(implicitPath, []byte(implicit), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{}
	bpGood := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil || len(bpGood.skillCatalog.Entries) == 0 {
		t.Fatalf("baseline: expected non-empty bootstrap-backed catalog, got %+v", bpGood.skillCatalog)
	}

	if err := os.Remove(implicitPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(implicitPath, 0o755); err != nil {
		t.Fatal(err)
	}

	bpError := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpError.skillCatalog == nil {
		t.Fatal("implicit-import read failure should reuse cached catalog, got nil")
	}
	if got := len(bpError.skillCatalog.Entries); got != len(bpGood.skillCatalog.Entries) {
		t.Fatalf("implicit-import read failure should reuse cached catalog: got %d entries want %d", got, len(bpGood.skillCatalog.Entries))
	}
}

func TestNewAgentBuildParams_BootstrapCommitChangeReusesCacheOnceThenClears(t *testing.T) {
	resetSkillCatalogCache()
	cityPath := t.TempDir()
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	bootstrapName := bootstrapPackNameForTest(t)
	source := "github.com/example/" + bootstrapName
	commitA := bootstrapName + "-commit-a"
	cacheDirA := globalRepoCachePathForTest(gcHome, source, commitA)
	writeCatalogFile(t, cacheDirA, "skills/"+bootstrapName+"-sample/SKILL.md", "bootstrap skill")
	implicitPath := filepath.Join(gcHome, "implicit-import.toml")
	writeImplicit := func(commit string) {
		t.Helper()
		implicit := "schema = 1\n\n[imports.\"" + bootstrapName + "\"]\nsource = \"" + source + "\"\nversion = \"0.1.0\"\ncommit = \"" + commit + "\"\n"
		if err := os.WriteFile(implicitPath, []byte(implicit), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeImplicit(commitA)
	cfg := &config.City{}
	bpGood := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGood.skillCatalog == nil || len(bpGood.skillCatalog.Entries) == 0 {
		t.Fatalf("baseline: expected non-empty bootstrap-backed catalog, got %+v", bpGood.skillCatalog)
	}

	writeImplicit(bootstrapName + "-commit-b")
	bpGrace := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpGrace.skillCatalog == nil {
		t.Fatal("bootstrap commit change should grace once with cached catalog, got nil")
	}
	if got := len(bpGrace.skillCatalog.Entries); got != len(bpGood.skillCatalog.Entries) {
		t.Fatalf("bootstrap commit change grace tick should reuse cached catalog: got %d entries want %d", got, len(bpGood.skillCatalog.Entries))
	}

	bpCleared := newAgentBuildParams("city", cityPath, cfg, nil, time.Unix(0, 0), nil, io.Discard)
	if bpCleared.skillCatalog == nil {
		t.Fatal("second bootstrap commit-change tick should clear to an empty catalog, not nil")
	}
	if got := len(bpCleared.skillCatalog.Entries); got != 0 {
		t.Fatalf("second bootstrap commit-change tick should clear stale cache: got %d entries", got)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

func replaceWithSelfSymlink(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
}

// TestResolveTemplateFPExtra_NotEmptyForPoolAgent pins the observed
// "FPExtra: map[] (len=0)" drift: a mayor-like or pool-like agent with
// MaxActiveSessions set and WakeMode != "" must never produce an empty
// FingerprintExtra, regardless of sessionProvider, catalog state, or
// agent struct shape. If a code path ever constructs tp with empty FPExtra
// for such an agent, the reconciler's stored fingerprint (built at session
// start with full FPExtra) will never match the reconcile-time computation
// and every tick drains the session.
//
// Matrix covers the inputs the reconcile-side build_params sees:
//   - sessionProvider: "tmux" (stage-2 eligible) vs "" (isStage2 returns
//     true for empty too) vs "subprocess" (ineligible, skills don't merge
//     but pool/wake must still populate FPExtra)
//   - skill catalog: loaded vs nil (simulates LoadCityCatalog failure)
//   - WakeMode: "fresh" vs "" vs "resume" (resume is intentionally
//     excluded from FPExtra; assert that only wake_mode drops, not pool.*)
func TestResolveTemplateFPExtra_NotEmptyForPoolAgent(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"fp-test\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sharedCat, err := materialize.LoadCityCatalog(filepath.Join(cityPath, "skills"))
	if err != nil {
		t.Fatal(err)
	}

	makeParams := func(sessionProvider string, skills *materialize.CityCatalog) *agentBuildParams {
		return &agentBuildParams{
			cityName:  "city",
			cityPath:  cityPath,
			workspace: &config.Workspace{Provider: "claude"},
			providers: map[string]config.ProviderSpec{
				"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)},
			},
			lookPath:        func(string) (string, error) { return "/bin/echo", nil },
			fs:              fsys.OSFS{},
			rigs:            []config.Rig{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			skillCatalog:    skills,
			sessionProvider: sessionProvider,
		}
	}

	cases := []struct {
		name            string
		sessionProvider string
		skills          *materialize.CityCatalog
		agent           *config.Agent
	}{
		{
			name:            "tmux+skills",
			sessionProvider: "tmux",
			skills:          &sharedCat,
			agent: &config.Agent{
				Name: "mayor", Scope: "city", Provider: "claude",
				MaxActiveSessions: intPtr(1), WakeMode: "fresh",
			},
		},
		{
			name:            "tmux+nil-catalog",
			sessionProvider: "tmux",
			skills:          nil,
			agent: &config.Agent{
				Name: "mayor", Scope: "city", Provider: "claude",
				MaxActiveSessions: intPtr(1), WakeMode: "fresh",
			},
		},
		{
			name:            "subprocess+nil-catalog",
			sessionProvider: "subprocess",
			skills:          nil,
			agent: &config.Agent{
				Name: "mayor", Scope: "city", Provider: "claude",
				MaxActiveSessions: intPtr(1), WakeMode: "fresh",
			},
		},
		{
			name:            "subprocess+resume-wake",
			sessionProvider: "subprocess",
			skills:          nil,
			agent: &config.Agent{
				Name: "claude", Dir: "gascity", Scope: "rig", Provider: "claude",
				MaxActiveSessions: intPtr(6), WakeMode: "resume",
			},
		},
		{
			name:            "tmux+pool+empty-wake",
			sessionProvider: "tmux",
			skills:          &sharedCat,
			agent: &config.Agent{
				Name: "claude", Dir: "gascity", Scope: "rig", Provider: "claude",
				MaxActiveSessions: intPtr(6),
			},
		},
	}

	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			fpExtra := buildFingerprintExtra(c.agent)
			tp, err := resolveTemplate(makeParams(c.sessionProvider, c.skills), c.agent, c.agent.QualifiedName(), fpExtra)
			if err != nil {
				t.Fatalf("resolveTemplate: %v", err)
			}
			if len(tp.FPExtra) == 0 {
				t.Fatalf("tp.FPExtra must not be empty for pool agent %q (MaxActiveSessions=%d wake_mode=%q provider=%q) — empty FPExtra is the observed drift signature in production (stored=7687ba... current=e3b0c44... = empty hash)",
					c.agent.QualifiedName(), func() int {
						if c.agent.MaxActiveSessions != nil {
							return *c.agent.MaxActiveSessions
						}
						return 0
					}(), c.agent.WakeMode, c.sessionProvider)
			}
			// At minimum, pool.min and pool.max must be present for any agent
			// with MaxActiveSessions set — those are pure identity and never
			// depend on catalog state or session provider.
			if _, has := tp.FPExtra["pool.max"]; !has {
				t.Errorf("tp.FPExtra missing pool.max for pool agent (FPExtra=%v)", tp.FPExtra)
			}
			if _, has := tp.FPExtra["pool.min"]; !has {
				t.Errorf("tp.FPExtra missing pool.min for pool agent (FPExtra=%v)", tp.FPExtra)
			}
		})
	}
}

// TestDoStart_FlagValidationRunsBeforeDriftCheck pins the ordering:
// the --file / --no-strict legacy-flag rejection must run before any
// supervisor drift side effects. Otherwise a malformed invocation
// (e.g. `gc start --file=foo <city>`) triggers a real supervisor
// restart and then fails with the flag error, an avoidable footgun.
func TestDoStart_FlagValidationRunsBeforeDriftCheck(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_DOLT", "skip")

	// Bootstrap a minimal city directory so requireBootstrappedCity
	// returns successfully and execution reaches the flag check.
	cityDir := filepath.Join(t.TempDir(), "test-city")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("mkdir city .gc: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	// Set extraConfigFiles to a non-empty value so the legacy-flag
	// rejection arm is selected.
	oldExtra := extraConfigFiles
	extraConfigFiles = []string{"some-extra.toml"}
	t.Cleanup(func() { extraConfigFiles = oldExtra })

	// Stub supervisorAliveHook to a non-zero PID so that, if drift
	// detection runs, it would take the drift-check path. We track
	// call count to confirm drift detection was NOT invoked.
	oldAlive := supervisorAliveHook
	aliveCalls := 0
	supervisorAliveHook = func() int {
		aliveCalls++
		return 4242
	}
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	var stdout, stderr bytes.Buffer
	code := doStartWithNameOverride([]string{cityDir}, false, &stdout, &stderr, "")

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--file and --no-strict only apply") {
		t.Errorf("stderr missing flag-rejection message:\n%s", stderr.String())
	}
	if aliveCalls != 0 {
		t.Errorf("supervisorAliveHook called %d times; drift check ran before flag validation", aliveCalls)
	}
	if strings.Contains(stdout.String(), "Drift detected:") || strings.Contains(stderr.String(), "Drift detected:") {
		t.Errorf("drift report printed despite flag rejection.\nstdout:\n%s\nstderr:\n%s",
			stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "Restarting supervisor") {
		t.Errorf("supervisor restart attempted despite flag rejection:\n%s", stdout.String())
	}
}

// The map-level guards above are necessary but were never sufficient: the
// session env is an OVERLAY, and every runtime lays it over an environment the
// child already has. internal/runtime/subprocess and internal/runtime/acp build
// exactly this — os.Environ() with the overlay appended — so this test spawns a
// real child that way and asks it what it actually sees. Deleting the key
// instead of pinning it empty passes every assertion on the map and fails here,
// which is how the leak shipped.
//
// The child is this test binary re-executed into maybeRunControllerTokenChildSpy
// rather than a shell one-liner: the leak is platform-neutral, so the check has
// to run everywhere the CLI runs, not only where a POSIX shell exists.
func TestPassthroughEnvWithholdsControllerTokenFromChildProcess(t *testing.T) {
	const token = "super-secret-controller-token"
	t.Setenv(convergence.TokenEnvVar, token)

	overlay := passthroughEnv()
	env := os.Environ()
	for k, v := range overlay {
		env = append(env, k+"="+v)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locating test binary: %v", err)
	}
	record := filepath.Join(t.TempDir(), "child-view")
	cmd := exec.Command(exe)
	env = append(env, controllerTokenChildSpyPath+"="+record)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("running child: %v\n%s", err, out)
	}

	out, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("reading child view of %s: %v", convergence.TokenEnvVar, err)
	}

	if got := string(out); got != "[]" {
		t.Errorf("child process saw %s = %s, want [] (present and empty); it inherited the controller's value", convergence.TokenEnvVar, got)
	}
	if strings.Contains(string(out), token) {
		t.Errorf("child process received the controller token: %s", out)
	}
}

// TestStartStandaloneBuildsSessionProviderFromResolvedCityConfig pins the
// wiring at cmd_start.go's provider-construction site: the provider must be
// built from the config and path gc start already resolved, not from a second,
// independent city rediscovery.
//
// The regression it guards is silent. The rediscovery path
// (newSessionProvider → loadSessionProviderContext) swallows both
// resolveCity() and loadCityConfig() errors and returns a cfg-less context, so
// tmuxConfigFromSession falls back through sc.Socket → cityName → "" and lands
// on the default tmux socket. Every socket-scoped operation then targets the
// wrong server while start still reports success.
//
// cwd is pointed at an empty directory so rediscovery cannot accidentally
// resolve this city: with the fix the captured socket is the configured label,
// and without it the capture is empty.
func TestStartStandaloneBuildsSessionProviderFromResolvedCityConfig(t *testing.T) {
	const (
		socketLabel = "bright-lights"
		cityName    = "socket-wiring-city"
	)

	cityPath := t.TempDir()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, cityPath)
	t.Chdir(t.TempDir())

	if err := os.MkdirAll(filepath.Join(cityPath, citylayout.RuntimeRoot), 0o755); err != nil {
		t.Fatalf("scaffold runtime root: %v", err)
	}
	cityTOML := "[workspace]\nname = \"" + cityName + "\"\n\n" +
		"[beads]\nprovider = \"file\"\n\n" +
		"[session]\nsocket = \"" + socketLabel + "\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	var (
		calls       int
		gotSocket   string
		gotCityName string
		gotCityPath string
	)
	oldBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })
	buildSessionProviderByName = func(_ *config.City, _ string, sc config.SessionConfig, resolvedName, resolvedPath string) (runtime.Provider, error) {
		calls++
		gotSocket, gotCityName, gotCityPath = sc.Socket, resolvedName, resolvedPath
		return runtime.NewFake(), nil
	}

	var stdout, stderr bytes.Buffer
	if code := doStartStandalone([]string{cityPath}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("doStartStandalone exit = %d, want 0\nstdout:\n%s\nstderr:\n%s",
			code, stdout.String(), stderr.String())
	}

	if calls == 0 {
		t.Fatal("buildSessionProviderByName never called; the seam no longer covers gc start's provider construction")
	}
	if gotSocket != socketLabel {
		t.Errorf("session socket = %q, want %q; gc start built its provider from a rediscovered city instead of the resolved config",
			gotSocket, socketLabel)
	}
	if gotCityName != cityName {
		t.Errorf("city name = %q, want %q", gotCityName, cityName)
	}
	if gotCityPath != cityPath {
		t.Errorf("city path = %q, want %q", gotCityPath, cityPath)
	}
}

// The idle tracker carries the progress-stall content anchor, so a city that
// sets only a stall timeout still gets one (ga-4m00q9q3).
func TestBuildIdleTracker_StallTimeoutOnlyBuildsTracker(t *testing.T) {
	tests := []struct {
		name    string
		session config.SessionConfig
		wantNil bool
	}{
		{name: "progress stall timeout", session: config.SessionConfig{ProgressStallTimeout: "30m"}},
		{name: "claim holder stall timeout", session: config.SessionConfig{ClaimHolderStallTimeout: "20m"}},
		{name: "no stall timeout", wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Session:   tt.session,
				Agents:    []config.Agent{{Name: "worker", StartCommand: "true"}},
			}
			it := buildIdleTracker(cfg, "test-city", "", runtime.NewFake())
			if tt.wantNil {
				if it != nil {
					t.Fatalf("buildIdleTracker = %#v, want nil with no idle or stall timeout", it)
				}
				return
			}
			if _, ok := it.(*memoryIdleTracker); !ok {
				t.Fatalf("buildIdleTracker = %#v, want a *memoryIdleTracker", it)
			}
		})
	}
}
