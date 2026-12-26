package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/runtime"
)

func TestIsStage2EligibleSession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		cityProvider string
		agentSession string
		wantEligible bool
	}{
		{"default empty → tmux (eligible)", "", "", true},
		{"tmux eligible", "tmux", "", true},
		// herdr executes PreStart via the herdr provider's runPreStart
		// before the agent is created (internal/runtime/herdr/provider.go).
		{"herdr eligible (executes PreStart)", "herdr", "", true},
		{"herdr + acp agent → ineligible", "herdr", "acp", false},
		// subprocess runtime does not execute PreStart in v0.15.1 —
		// ineligible per Phase 3 pass-1 review.
		{"subprocess ineligible (no PreStart execution)", "subprocess", "", false},
		{"k8s ineligible", "k8s", "", false},
		{"acp city ineligible", "acp", "", false},
		{"hybrid ineligible", "hybrid", "", false},
		{"exec prefix ineligible", "exec:./run.sh", "", false},
		{"fake ineligible", "fake", "", false},
		{"tmux + acp agent → ineligible", "tmux", "acp", false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			agent := &config.Agent{Session: c.agentSession}
			got := isStage2EligibleSession(materializationRuntimeFor(nil, "city", "/city", c.cityProvider), agent)
			if got != c.wantEligible {
				t.Fatalf("isStage2EligibleSession(%q, %q) = %v, want %v",
					c.cityProvider, c.agentSession, got, c.wantEligible)
			}
		})
	}
}

func TestCanStage1Materialize(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		cityProvider string
		agentSession string
		wantEligible bool
	}{
		{"default empty → tmux (eligible)", "", "", true},
		{"tmux eligible", "tmux", "", true},
		{"subprocess eligible (host filesystem view)", "subprocess", "", true},
		{"herdr eligible", "herdr", "", true},
		{"tmux + acp agent → ineligible", "tmux", "acp", false},
		{"k8s ineligible", "k8s", "", false},
		{"acp city ineligible", "acp", "", false},
		{"hybrid ineligible", "hybrid", "", false},
		{"ssh ineligible", "ssh:host", "", false},
		{"exec prefix ineligible (no host capability source yet)", "exec:./run.sh", "", false},
		{"fake ineligible", "fake", "", false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			agent := &config.Agent{Session: c.agentSession}
			got := canStage1Materialize(materializationRuntimeFor(nil, "city", "/city", c.cityProvider), agent)
			if got != c.wantEligible {
				t.Fatalf("canStage1Materialize(%q, %q) = %v, want %v",
					c.cityProvider, c.agentSession, got, c.wantEligible)
			}
		})
	}
}

// TestMaterializationGatesAdmitByCapability pins the regression from
// gastownhall/gascity#9006 item (3a): the skill/MCP gates admit a runtime by
// what it guarantees, never by its selection name. A name no gate has ever
// heard of passes when its runtime reports the capability, and fails when it
// does not.
func TestMaterializationGatesAdmitByCapability(t *testing.T) {
	t.Parallel()
	const unknown = "runtime-no-gate-has-heard-of"
	cases := []struct {
		name       string
		host       runtime.HostCapabilities
		agent      config.Agent
		wantStage1 bool
		wantStage2 bool
	}{
		{"no capability", runtime.HostCapabilities{}, config.Agent{}, false, false},
		{"host filesystem only", runtime.HostCapabilities{SharesHostFilesystem: true}, config.Agent{}, true, false},
		{"host filesystem and host PreStart", runtime.HostCapabilities{SharesHostFilesystem: true, RunsHostPreStart: true}, config.Agent{}, true, true},
		// A runtime that runs PreStart on the host but whose sessions do not
		// read the host filesystem would materialize into files its agents
		// never see.
		{"host PreStart without host filesystem", runtime.HostCapabilities{RunsHostPreStart: true}, config.Agent{}, false, false},
		{"acp agent overrides capability", runtime.HostCapabilities{SharesHostFilesystem: true, RunsHostPreStart: true}, config.Agent{Session: "acp"}, false, false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			rt := materializationRuntime{name: unknown, host: c.host}
			if got := canStage1Materialize(rt, &c.agent); got != c.wantStage1 {
				t.Errorf("canStage1Materialize(%+v) = %v, want %v", c.host, got, c.wantStage1)
			}
			if got := isStage2EligibleSession(rt, &c.agent); got != c.wantStage2 {
				t.Errorf("isStage2EligibleSession(%+v) = %v, want %v", c.host, got, c.wantStage2)
			}
		})
	}
}

// TestMaterializationGateLegacyNamesAreFrozen guards the expand/contract
// migration of the skill/MCP gates (gastownhall/gascity#9006 item 3a). The
// legacy name sets exist only so the capability predicate could be introduced
// without changing which runtimes pass; they must never grow. A new runtime
// passes by reporting runtime.HostCapabilities from its registry registration
// (see buildRuntimeRegistry), not by adding its name here.
func TestMaterializationGateLegacyNamesAreFrozen(t *testing.T) {
	t.Parallel()
	wantStage1 := []string{"", "herdr", "subprocess", "tmux"}
	wantStage2 := []string{"", "herdr", "tmux"}
	if got := sortedKeys(legacyStage1RuntimeNames); !reflect.DeepEqual(got, wantStage1) {
		t.Fatalf("legacyStage1RuntimeNames = %q, want exactly %q: report the capability from the runtime's registration instead of naming it", got, wantStage1)
	}
	if got := sortedKeys(legacyStage2RuntimeNames); !reflect.DeepEqual(got, wantStage2) {
		t.Fatalf("legacyStage2RuntimeNames = %q, want exactly %q: report the capability from the runtime's registration instead of naming it", got, wantStage2)
	}
}

// TestMaterializationGateLegacyNamesPassByCapability proves the contract step
// is safe: every legacy name already passes its gate on capability alone, so
// deleting the name path changes no admission.
func TestMaterializationGateLegacyNamesPassByCapability(t *testing.T) {
	t.Parallel()
	agent := &config.Agent{}
	for name := range legacyStage1RuntimeNames {
		rt := materializationRuntimeFor(nil, "city", "/city", name)
		rt.name = "capability-only"
		if !canStage1Materialize(rt, agent) {
			t.Errorf("legacy stage-1 runtime %q does not pass on capability alone (host = %+v)", name, rt.host)
		}
	}
	for name := range legacyStage2RuntimeNames {
		rt := materializationRuntimeFor(nil, "city", "/city", name)
		rt.name = "capability-only"
		if !isStage2EligibleSession(rt, agent) {
			t.Errorf("legacy stage-2 runtime %q does not pass on capability alone (host = %+v)", name, rt.host)
		}
	}
}

// TestMaterializationRuntimeForPackRuntimeReadsItsCapabilities proves a
// pack-declared runtime and an exec: selection reach the gates through the
// exec host-capability source, not through a name.
func TestMaterializationRuntimeForPackRuntimeReadsItsCapabilities(t *testing.T) {
	var calls []string
	stubExecRuntimeHostCapabilities(t, func(script, _, _ string) runtime.HostCapabilities {
		calls = append(calls, script)
		return runtime.HostCapabilities{SharesHostFilesystem: true, RunsHostPreStart: true}
	})
	cfg := &config.City{Runtimes: map[string]config.DiscoveredRuntime{
		"pack-rt": {Name: "pack-rt", Command: "/packs/rt/bin/gc-runtime"},
	}}
	agent := &config.Agent{}
	for _, name := range []string{"pack-rt", "exec:/opt/bin/gc-session"} {
		rt := materializationRuntimeFor(cfg, "city", "/city", name)
		if !canStage1Materialize(rt, agent) || !isStage2EligibleSession(rt, agent) {
			t.Errorf("runtime %q with host capabilities did not pass the gates (host = %+v)", name, rt.host)
		}
	}
	want := []string{"/packs/rt/bin/gc-runtime", "/opt/bin/gc-session"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("exec host-capability source called with %q, want %q", calls, want)
	}
}

func stubExecRuntimeHostCapabilities(t *testing.T, f func(script, cityName, cityPath string) runtime.HostCapabilities) {
	t.Helper()
	prev := execRuntimeHostCapabilities
	execRuntimeHostCapabilities = f
	t.Cleanup(func() { execRuntimeHostCapabilities = prev })
}

func TestAgentScopeRoot(t *testing.T) {
	t.Parallel()
	rigs := []config.Rig{
		{Name: "fe", Path: "/rigs/fe"},
		{Name: "be", Path: "/rigs/be"},
	}
	cases := []struct {
		name  string
		agent config.Agent
		want  string
	}{
		{"city-scoped returns cityPath", config.Agent{Scope: "city"}, "/city"},
		{"rig-scoped returns rig path", config.Agent{Scope: "rig", Dir: "fe"}, "/rigs/fe"},
		{"empty scope defaults to rig", config.Agent{Dir: "be"}, "/rigs/be"},
		{"unknown rig falls back to cityPath", config.Agent{Scope: "rig", Dir: "unknown"}, "/city"},
		{"empty dir rig-scope falls back", config.Agent{Scope: "rig"}, "/city"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := agentScopeRoot(&c.agent, "/city", rigs)
			if got != c.want {
				t.Fatalf("agentScopeRoot(%+v) = %q, want %q", c.agent, got, c.want)
			}
		})
	}
}

func TestAgentRigScopeName(t *testing.T) {
	t.Parallel()

	rigs := []config.Rig{
		{Name: "fe", Path: "/rigs/fe"},
		{Name: "be", Path: "/rigs/be"},
	}
	cases := []struct {
		name  string
		agent *config.Agent
		want  string
	}{
		{name: "nil agent", agent: nil, want: ""},
		{name: "city-scoped matching dir stays city", agent: &config.Agent{Scope: "city", Dir: "fe"}, want: ""},
		{name: "rig-scoped matching dir uses rig", agent: &config.Agent{Scope: "rig", Dir: "fe"}, want: "fe"},
		{name: "empty scope matching dir defaults to rig", agent: &config.Agent{Dir: "be"}, want: "be"},
		{name: "plain dir not a rig", agent: &config.Agent{Dir: "workdir"}, want: ""},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := agentRigScopeName(c.agent, rigs); got != c.want {
				t.Fatalf("agentRigScopeName(%+v) = %q, want %q", c.agent, got, c.want)
			}
		})
	}
}

func TestEffectiveSkillsForAgentFourBranches(t *testing.T) {
	t.Parallel()

	// Build a tiny catalog with one shared entry.
	tmp := t.TempDir()
	sharedSkill := filepath.Join(tmp, "shared", "plan")
	mustCreateSkill(t, sharedSkill)
	shared := materialize.CityCatalog{
		Entries:    []materialize.SkillEntry{{Name: "plan", Source: sharedSkill, Origin: "city"}},
		OwnedRoots: []string{filepath.Dir(sharedSkill)},
	}

	// Branch 1: eligible + shared catalog.
	t.Run("claude eligible shared catalog", func(t *testing.T) {
		t.Parallel()
		a := &config.Agent{Provider: "claude"}
		desired := effectiveSkillsForAgent(&shared, a, "", nil, nil)
		if len(desired) != 1 || desired[0].Name != "plan" {
			t.Fatalf("desired = %+v", desired)
		}
	})

	// Branch 2: ineligible provider (copilot) returns nothing — no sink.
	t.Run("copilot provider has no sink", func(t *testing.T) {
		t.Parallel()
		a := &config.Agent{Provider: "copilot"}
		desired := effectiveSkillsForAgent(&shared, a, "", nil, nil)
		if desired != nil {
			t.Fatalf("want nil, got %+v", desired)
		}
	})

	// Branch 3: eligible provider + per-agent local skills overlay.
	t.Run("agent-local catalog overlay", func(t *testing.T) {
		t.Parallel()
		agentDir := filepath.Join(tmp, "agents", "mayor", "skills")
		mustCreateSkill(t, filepath.Join(agentDir, "private"))
		a := &config.Agent{Provider: "codex", SkillsDir: agentDir}
		desired := effectiveSkillsForAgent(&shared, a, "", nil, nil)
		names := namesOf(desired)
		if !reflect.DeepEqual(names, []string{"plan", "private"}) {
			t.Fatalf("names = %v", names)
		}
	})

	// Branch 4: city catalog nil (load failed) — agent-local skills still work.
	t.Run("nil city catalog + agent-local only", func(t *testing.T) {
		t.Parallel()
		agentDir := filepath.Join(tmp, "agents", "solo", "skills")
		mustCreateSkill(t, filepath.Join(agentDir, "only"))
		a := &config.Agent{Provider: "gemini", SkillsDir: agentDir}
		desired := effectiveSkillsForAgent(nil, a, "", nil, nil)
		if len(desired) != 1 || desired[0].Name != "only" {
			t.Fatalf("desired = %+v", desired)
		}
	})

	// Empty catalog + no agent skills → nothing.
	t.Run("no skills anywhere", func(t *testing.T) {
		t.Parallel()
		a := &config.Agent{Provider: "claude"}
		empty := materialize.CityCatalog{}
		desired := effectiveSkillsForAgent(&empty, a, "", nil, nil)
		if desired != nil {
			t.Fatalf("want nil, got %+v", desired)
		}
	})

	// Workspace-provider fallback: agent without explicit provider
	// inherits from workspace. Regression for the latent bug found
	// during Phase 4B acceptance testing.
	t.Run("agent inherits workspace provider", func(t *testing.T) {
		t.Parallel()
		a := &config.Agent{Name: "mayor"} // Provider="" — inherits.
		desired := effectiveSkillsForAgent(&shared, a, "claude", nil, nil)
		if len(desired) != 1 || desired[0].Name != "plan" {
			t.Fatalf("desired = %+v (workspace-provider fallback broken)", desired)
		}
	})

	// Agent-catalog load error surfaces on stderr — regression for
	// Phase 3 pass-1 Claude finding #4. Use a directory with
	// no-read permissions so os.ReadDir fails with an error that
	// is NOT ErrNotExist (which readSkillDir handles specially).
	t.Run("agent catalog load error logs to stderr", func(t *testing.T) {
		t.Parallel()
		unreadable := filepath.Join(tmp, "unreadable-skills")
		if err := os.Mkdir(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		// Restore perms at cleanup so t.TempDir can remove the tree.
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o755) })

		// Running as root would bypass the permissions check. Skip if
		// the unreadable dir is actually readable (e.g., in CI root).
		if _, err := os.ReadDir(unreadable); err == nil {
			t.Skip("environment ignores chmod 000 (likely running as root)")
		}

		a := &config.Agent{Name: "mayor", Provider: "claude", SkillsDir: unreadable}
		var buf strings.Builder
		_ = effectiveSkillsForAgent(&shared, a, "", nil, &buf)
		if !strings.Contains(buf.String(), "LoadAgentCatalog") {
			t.Errorf("expected stderr to mention LoadAgentCatalog, got %q", buf.String())
		}
	})
}

func TestSharedSkillCatalogForAgentDoesNotFallBackWhenRigCatalogFails(t *testing.T) {
	t.Parallel()

	cityPath := t.TempDir()
	writeSkillSource(t, filepath.Join(cityPath, "skills", "city-shared"))

	badRigCatalog := filepath.Join(cityPath, "broken-rig-catalog")
	if err := os.Mkdir(badRigCatalog, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(badRigCatalog, 0o755) })
	if _, err := os.ReadDir(badRigCatalog); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	cfg := &config.City{
		PackSkillsDir: filepath.Join(cityPath, "skills"),
		Rigs:          []config.Rig{{Name: "fe", Path: filepath.Join(cityPath, "rigs", "fe")}},
		RigPackSkills: map[string][]config.DiscoveredSkillCatalog{
			"fe": {{
				SourceDir:   badRigCatalog,
				BindingName: "ops",
				PackName:    "helper",
			}},
		},
	}

	var stderr strings.Builder
	params := newAgentBuildParams("test-city", cityPath, cfg, nil, time.Now(), nil, &stderr)
	if params.skillCatalog == nil {
		t.Fatal("city skill catalog should still load")
	}
	if got := params.sharedSkillCatalogForAgent(&config.Agent{Name: "rig-agent", Scope: "rig", Dir: "fe"}); got != nil {
		t.Fatalf("sharedSkillCatalogForAgent() = %+v, want nil when rig catalog load fails", got)
	}
	if !strings.Contains(stderr.String(), `LoadCityCatalog rig "fe"`) {
		t.Fatalf("stderr = %q, want rig catalog load error", stderr.String())
	}
}

func TestSharedSkillCatalogForAgentUsesCachedRigCatalogAfterFailure(t *testing.T) {
	resetSkillCatalogCache()

	cityPath := t.TempDir()
	writeSkillSource(t, filepath.Join(cityPath, "skills", "city-shared"))
	realRigCatalog := filepath.Join(cityPath, "real-rig-skills")
	rigCatalog := filepath.Join(cityPath, "rig-skills-link")
	writeSkillSource(t, filepath.Join(realRigCatalog, "ops"))
	symlinkOrSkip(t, realRigCatalog, rigCatalog)

	cfg := &config.City{
		PackSkillsDir: filepath.Join(cityPath, "skills"),
		Rigs:          []config.Rig{{Name: "fe", Path: filepath.Join(cityPath, "rigs", "fe")}},
		RigPackSkills: map[string][]config.DiscoveredSkillCatalog{
			"fe": {{
				SourceDir:   rigCatalog,
				BindingName: "ops",
				PackName:    "helper",
			}},
		},
	}
	agent := &config.Agent{Name: "rig-agent", Scope: "rig", Dir: "fe"}

	params := newAgentBuildParams("test-city", cityPath, cfg, nil, time.Now(), nil, nil)
	if got := params.sharedSkillCatalogForAgent(agent); got == nil || len(got.Entries) == 0 {
		t.Fatalf("baseline sharedSkillCatalogForAgent() = %+v, want non-empty rig catalog", got)
	}

	replaceWithSelfSymlink(t, rigCatalog)
	var stderr strings.Builder
	params = newAgentBuildParams("test-city", cityPath, cfg, nil, time.Now(), nil, &stderr)
	got := params.sharedSkillCatalogForAgent(agent)
	if got == nil || len(got.Entries) == 0 {
		t.Fatalf("sharedSkillCatalogForAgent() = %+v, want cached rig catalog after transient failure", got)
	}
	if !strings.Contains(stderr.String(), `LoadCityCatalog rig "fe"`) {
		t.Errorf("stderr = %q, want rig catalog load error", stderr.String())
	}
}

func TestNewAgentBuildParams_EmptyRigCatalogClearsLastGoodCatalog(t *testing.T) {
	resetSkillCatalogCache()

	cityPath := t.TempDir()
	realRigCatalog := filepath.Join(cityPath, "rig-skills")
	writeSkillSource(t, filepath.Join(realRigCatalog, "ops"))
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "fe", Path: filepath.Join(cityPath, "rigs", "fe")}},
		RigPackSkills: map[string][]config.DiscoveredSkillCatalog{
			"fe": {{
				SourceDir:   realRigCatalog,
				BindingName: "ops",
				PackName:    "helper",
			}},
		},
	}
	agent := &config.Agent{Name: "rig-agent", Scope: "rig", Dir: "fe"}

	params := newAgentBuildParams("test-city", cityPath, cfg, nil, time.Now(), nil, nil)
	if got := params.sharedSkillCatalogForAgent(agent); got == nil || len(got.Entries) == 0 {
		t.Fatalf("baseline sharedSkillCatalogForAgent() = %+v, want non-empty rig catalog", got)
	}

	if err := os.RemoveAll(filepath.Join(realRigCatalog, "ops")); err != nil {
		t.Fatal(err)
	}
	params = newAgentBuildParams("test-city", cityPath, cfg, nil, time.Now(), nil, nil)
	got := params.sharedSkillCatalogForAgent(agent)
	if got == nil {
		t.Fatal("empty successful rig catalog should be represented as an empty catalog, not nil")
	}
	if len(got.Entries) != 0 {
		t.Fatalf("empty successful rig catalog reused stale cache with %d entries", len(got.Entries))
	}
}

func TestMergeSkillFingerprintEntries(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	mustCreateSkill(t, filepath.Join(tmp, "alpha"))
	mustCreateSkill(t, filepath.Join(tmp, "beta"))
	desired := []materialize.SkillEntry{
		{Name: "alpha", Source: filepath.Join(tmp, "alpha")},
		{Name: "beta", Source: filepath.Join(tmp, "beta")},
	}

	// Nil fpExtra: allocates and populates.
	got := mergeSkillFingerprintEntries(nil, desired)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2; %+v", len(got), got)
	}
	for _, name := range []string{"skills:alpha", "skills:beta"} {
		if got[name] == "" {
			t.Errorf("missing or empty %q in %+v", name, got)
		}
	}

	// Non-nil fpExtra: preserves existing keys.
	base := map[string]string{"pool.max": "3"}
	got = mergeSkillFingerprintEntries(base, desired)
	if got["pool.max"] != "3" {
		t.Errorf("existing key dropped: %+v", got)
	}
	if got["skills:alpha"] == "" {
		t.Errorf("skills:alpha missing: %+v", got)
	}

	// Empty desired: returns input unchanged.
	orig := map[string]string{"x": "y"}
	got = mergeSkillFingerprintEntries(orig, nil)
	if !reflect.DeepEqual(got, orig) {
		t.Errorf("empty desired modified map: got %+v, want %+v", got, orig)
	}
}

// TestMergeSkillFingerprintEntriesPrefixPartitioning asserts that the
// "skills:" prefix keeps entries from colliding with other
// fpExtra keys like "skills_dir" that might conceivably be added later.
func TestMergeSkillFingerprintEntriesPrefixPartitioning(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	mustCreateSkill(t, filepath.Join(tmp, "x"))
	desired := []materialize.SkillEntry{{Name: "x", Source: filepath.Join(tmp, "x")}}

	got := mergeSkillFingerprintEntries(nil, desired)
	for k := range got {
		if !strings.HasPrefix(k, "skills:") {
			t.Errorf("non-prefix key present: %q", k)
		}
	}
}

func TestEffectiveInjectAssignedSkills(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	cases := []struct {
		name string
		ptr  *bool
		want bool
	}{
		{"nil defaults to true", nil, true},
		{"explicit true", &yes, true},
		{"explicit false", &no, false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			agent := &config.Agent{InjectAssignedSkills: c.ptr}
			if got := effectiveInjectAssignedSkills(agent); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	if effectiveInjectAssignedSkills(nil) {
		t.Error("nil agent should not inject")
	}
}

func TestBuildAssignedSkillsPromptFragmentPartitions(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "code-review", Source: "/x", Origin: "city", Description: "Review pull requests"},
			{Name: "gc-work", Source: "/y", Origin: "core", Description: "Working with beads"},
			{Name: "planning", Source: "/z", Origin: "city", Description: "Shared planning"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "mayor-planning", Source: "/a", Origin: "agent", Description: "Mayor-only strategy"},
			// Overrides shared "planning" — should NOT appear in the shared section.
			{Name: "planning", Source: "/b", Origin: "agent", Description: "Mayor's planning override"},
		},
	}
	a := &config.Agent{Name: "mayor", Scope: "city"}
	got := buildAssignedSkillsPromptFragment(a, city, agentCat, "")

	mustContain := []string{
		"## Skills available to this session",
		"You are `mayor`",
		"### Assigned to you",
		"`mayor-planning` — Mayor-only strategy",
		"`planning` — Mayor's planning override",
		"### Shared in this scope",
		"`code-review` — Review pull requests *(city)*",
		"`gc-work` — Working with beads *(core)*",
	}
	for _, want := range mustContain {
		if !strings.Contains(got, want) {
			t.Errorf("fragment missing %q:\n%s", want, got)
		}
	}

	// Agent-local "planning" must SHADOW the city "planning" from the
	// shared section — agents should see their override, not the
	// conflicting shared entry.
	if strings.Contains(got, "Shared planning") {
		t.Errorf("shared section still lists the shadowed city planning entry:\n%s", got)
	}
}

func TestBuildAssignedSkillsPromptFragmentEmptyInputs(t *testing.T) {
	t.Parallel()
	a := &config.Agent{Name: "x"}
	if got := buildAssignedSkillsPromptFragment(a, nil, materialize.AgentCatalog{}, ""); got != "" {
		t.Errorf("empty inputs should return empty fragment, got: %q", got)
	}
	// City-only (no agent-local) still renders, just without the Assigned section.
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "gc-work", Source: "/x", Origin: "core", Description: "Work stuff"},
		},
	}
	got := buildAssignedSkillsPromptFragment(a, city, materialize.AgentCatalog{}, "")
	if got == "" {
		t.Fatal("expected non-empty fragment when city catalog has entries")
	}
	if strings.Contains(got, "### Assigned to you") {
		t.Errorf("should not render Assigned section when no agent-local skills:\n%s", got)
	}
	if !strings.Contains(got, "### Shared") {
		t.Errorf("should render Shared section:\n%s", got)
	}
}

func TestBuildAssignedSkillsPromptFragmentAgentOnlyNoCity(t *testing.T) {
	t.Parallel()
	a := &config.Agent{Name: "solo"}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{{Name: "only-mine", Source: "/x", Origin: "agent"}},
	}
	got := buildAssignedSkillsPromptFragment(a, nil, agentCat, "")
	if got == "" {
		t.Fatal("agent-local-only should still render")
	}
	if !strings.Contains(got, "### Assigned to you") {
		t.Errorf("missing Assigned section:\n%s", got)
	}
	if strings.Contains(got, "### Shared") {
		t.Errorf("Shared section should not render when no city catalog:\n%s", got)
	}
}

func TestBuildAssignedSkillsPromptFragmentOmitsDescriptionWhenMissing(t *testing.T) {
	t.Parallel()
	a := &config.Agent{Name: "x"}
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "bare", Source: "/x", Origin: "city"}, // no Description
		},
	}
	got := buildAssignedSkillsPromptFragment(a, city, materialize.AgentCatalog{}, "")
	// Name present, no dash-separator.
	if !strings.Contains(got, "`bare`") {
		t.Errorf("missing bare skill name:\n%s", got)
	}
	if strings.Contains(got, "`bare` — ") {
		t.Errorf("should not render em-dash separator when description is empty:\n%s", got)
	}
}

func TestBuildAssignedSkillsPromptFragmentShowsFrontmatterName(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.gc-work", Source: "/x", Origin: "core", Description: "Working with beads", FrontmatterName: "gc-work"},
			{Name: "core.bare", Source: "/y", Origin: "core", FrontmatterName: "  bare-skill  "},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "local-dir", Source: "/a", Origin: "agent", Description: "Local skill", FrontmatterName: "local-name"},
			{Name: "tools.lint", Source: "/l", Origin: "agent", FrontmatterName: "lint"},
			// No description: the annotation still renders.
			{Name: "bare", Source: "/b", Origin: "agent", FrontmatterName: "bare-tool"},
		},
	}
	got := buildAssignedSkillsPromptFragment(&config.Agent{Name: "worker", Scope: "city"}, city, agentCat, "")
	for _, want := range []string{
		"### Assigned to you\n\n- `local-dir` (SKILL.md name: `local-name`) — Local skill\n",
		"- `tools.lint` (SKILL.md name: `lint`)\n",
		"- `bare` (SKILL.md name: `bare-tool`)\n",
		"- `core.gc-work` (SKILL.md name: `gc-work`) — Working with beads *(core)*\n",
		"- `core.bare` (SKILL.md name: `bare-skill`) *(core)*\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fragment missing %q:\n%s", want, got)
		}
	}
}

func TestBuildAssignedSkillsPromptFragmentFrontmatterNameMatchesOrEmpty(t *testing.T) {
	t.Parallel()
	entries := func(clearNames bool) []materialize.SkillEntry {
		out := []materialize.SkillEntry{
			{Name: "plan", Source: "/a", Origin: "city", Description: "Plan the work", FrontmatterName: "plan"},
			{Name: "padded", Source: "/b", Origin: "city", FrontmatterName: "  padded  "},
			{Name: "unnamed", Source: "/c", Origin: "core", Description: "No name key"},
			{Name: "blank", Source: "/d", Origin: "core", Description: "Blank name", FrontmatterName: "   "},
		}
		if clearNames {
			for i := range out {
				out[i].FrontmatterName = ""
			}
		}
		return out
	}
	a := &config.Agent{Name: "worker", Scope: "city"}
	got := buildAssignedSkillsPromptFragment(a,
		&materialize.CityCatalog{Entries: entries(false)},
		materialize.AgentCatalog{Entries: entries(false)[:2]}, "")
	want := buildAssignedSkillsPromptFragment(a,
		&materialize.CityCatalog{Entries: entries(true)},
		materialize.AgentCatalog{Entries: entries(true)[:2]}, "")
	if got != want {
		t.Errorf("fragment changed for names that match or are empty:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "SKILL.md name") {
		t.Errorf("fragment annotates a name that matches or is empty:\n%s", got)
	}
	if !strings.Contains(got, "- `plan` — Plan the work\n") || !strings.Contains(got, "- `unnamed` — No name key *(core)*\n") {
		t.Errorf("fragment lost the existing bullet shape:\n%s", got)
	}

	// Shared entries whose name matches, is absent, or is whitespace-only
	// keep their exact unannotated bullets.
	shared := buildAssignedSkillsPromptFragment(&config.Agent{Name: "x", Scope: "city"},
		&materialize.CityCatalog{Entries: []materialize.SkillEntry{
			{Name: "plan", Source: "/p", Origin: "city", Description: "d", FrontmatterName: "plan"},
			{Name: "blank", Source: "/b", Origin: "city", Description: "d"},
			{Name: "spaces", Source: "/s", Origin: "city", Description: "d", FrontmatterName: "   "},
		}},
		materialize.AgentCatalog{}, "")
	for _, want := range []string{
		"- `plan` — d *(city)*\n",
		"- `blank` — d *(city)*\n",
		"- `spaces` — d *(city)*\n",
	} {
		if !strings.Contains(shared, want) {
			t.Errorf("shared fragment missing %q:\n%s", want, shared)
		}
	}
}

// TestBuildAssignedSkillsPromptFragmentOpencodeNames pins the opencode
// appendix: each bullet leads with the SKILL.md declared name (the name
// opencode 1.x registers), labels a differing directory ID and the skill's
// file, falls back to file guidance when no declared name is available
// (including entries from snapshots written before the field existed), and
// the guidance never claims skill bodies load automatically (#8501).
func TestBuildAssignedSkillsPromptFragmentOpencodeNames(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.task-helper", Source: "/p/task-helper", Origin: "core", Description: "Help with tasks", FrontmatterName: "task-helper"},
			{Name: "plan", Source: "/c/plan", Origin: "city", Description: "Plan the work", FrontmatterName: "plan"},
			{Name: "core.padded", Source: "/p/padded", Origin: "core", FrontmatterName: "  padded  "},
			// A snapshot written before declared names were recorded
			// decodes with no FrontmatterName.
			{Name: "core.legacy", Source: "/p/legacy", Origin: "core", Description: "Older snapshot"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "local-dir", Source: "/a/local-dir", Origin: "agent", Description: "Local skill", FrontmatterName: "local-name"},
			{Name: "mine", Source: "/a/mine", Origin: "agent", FrontmatterName: "mine"},
			{Name: "blank", Source: "/a/blank", Origin: "agent", FrontmatterName: "   "},
		},
	}
	got := buildAssignedSkillsPromptFragment(&config.Agent{Name: "coder", Scope: "city"}, city, agentCat, "opencode")
	want := "## Skills available to this session\n\n" +
		"You are `coder`. The following skills are materialized in your provider's skill directory (`.opencode/skills`). opencode discovers them there; a skill's instructions reach you when you invoke it with the `skill` tool or read its SKILL.md file.\n\n" +
		"Each bullet leads with the skill's declared name — the `name:` in its SKILL.md frontmatter — which is the name to pass to the `skill` tool. When the skill's directory ID differs, the bullet labels it along with the skill's file: if the `skill` tool lists skills by directory ID instead, use the labeled directory ID. If the `skill` tool lists neither name, or a skill has no declared name, read the listed SKILL.md file rather than retrying a name the tool did not list.\n\n" +
		"### Assigned to you\n\n" +
		"- `local-name` (directory ID `local-dir`; file `.opencode/skills/local-dir/SKILL.md`) — Local skill\n" +
		"- `mine`\n" +
		"- directory ID `blank` (file `.opencode/skills/blank/SKILL.md`; no declared name, so read this file)\n" +
		"\n" +
		"### Shared in this scope\n\n" +
		"- `task-helper` (directory ID `core.task-helper`; file `.opencode/skills/core.task-helper/SKILL.md`) — Help with tasks *(core)*\n" +
		"- `plan` — Plan the work *(city)*\n" +
		"- `padded` (directory ID `core.padded`; file `.opencode/skills/core.padded/SKILL.md`) *(core)*\n" +
		"- directory ID `core.legacy` (file `.opencode/skills/core.legacy/SKILL.md`; no declared name, so read this file) — Older snapshot *(core)*\n" +
		"\n" +
		"These are discovery-time hints, not execution gates — opencode discovers every skill in the sink directory regardless of what this appendix lists.\n"
	if got != want {
		t.Errorf("opencode fragment:\n%s\nwant:\n%s", got, want)
	}
	for _, banned := range []string{"load automatically", "SKILL.md name:", "/p/", "/a/"} {
		if strings.Contains(got, banned) {
			t.Errorf("opencode fragment contains %q:\n%s", banned, got)
		}
	}
}

// TestBuildAssignedSkillsPromptFragmentOpencodeCollisions pins that when
// visible skills (after agent-local shadowing by catalog name) share a
// declared name, every entry stays listed with its own file and origin, and
// one note, sorted by name, points the agent at the files without naming a
// registration winner.
func TestBuildAssignedSkillsPromptFragmentOpencodeCollisions(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.review", Source: "/p/review", Origin: "core", FrontmatterName: "review"},
			{Name: "core.task-helper", Source: "/p/task-helper", Origin: "core", Description: "Core helper", FrontmatterName: "task-helper"},
			{Name: "extra.task-helper", Source: "/e/task-helper", Origin: "extra", Description: "Extra helper", FrontmatterName: "task-helper"},
			// Shadowed by the agent-local plan below, so plan is no collision.
			{Name: "plan", Source: "/c/plan", Origin: "city", FrontmatterName: "plan"},
			{Name: "solo", Source: "/c/solo", Origin: "city", FrontmatterName: "solo"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "plan", Source: "/a/plan", Origin: "agent", FrontmatterName: "plan"},
			// Same declared name as core.review, under its own directory.
			{Name: "review", Source: "/a/review", Origin: "agent", FrontmatterName: "review"},
		},
	}
	got := buildAssignedSkillsPromptFragment(&config.Agent{Name: "coder", Scope: "city"}, city, agentCat, "opencode")
	for _, want := range []string{
		"### Assigned to you\n\n" +
			"- `plan`\n" +
			"- `review` (file `.opencode/skills/review/SKILL.md`)\n\n",
		"### Shared in this scope\n\n" +
			"- `review` (directory ID `core.review`; file `.opencode/skills/core.review/SKILL.md`) *(core)*\n" +
			"- `task-helper` (directory ID `core.task-helper`; file `.opencode/skills/core.task-helper/SKILL.md`) — Core helper *(core)*\n" +
			"- `task-helper` (directory ID `extra.task-helper`; file `.opencode/skills/extra.task-helper/SKILL.md`) — Extra helper *(extra)*\n" +
			"- `solo` *(city)*\n\n",
		"Declared-name collisions: more than one skill here declares the same name, and the `skill` tool may register only one of them under it. Choose by file rather than by name: " +
			"`review` is declared by `.opencode/skills/core.review/SKILL.md` and `.opencode/skills/review/SKILL.md`; " +
			"`task-helper` is declared by `.opencode/skills/core.task-helper/SKILL.md` and `.opencode/skills/extra.task-helper/SKILL.md`.\n\n" +
			"These are discovery-time hints",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fragment missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "Declared-name collisions"); n != 1 {
		t.Errorf("collision notes = %d, want 1:\n%s", n, got)
	}
	if strings.Contains(got, "`plan` is declared by") || strings.Contains(got, "/c/plan") {
		t.Errorf("shadowed plan reported as a collision:\n%s", got)
	}

	// Three skills sharing one name are all listed in the one note.
	three := buildAssignedSkillsPromptFragment(&config.Agent{Name: "coder", Scope: "city"},
		&materialize.CityCatalog{Entries: []materialize.SkillEntry{
			{Name: "a.x", Source: "/a", Origin: "a", FrontmatterName: "x"},
			{Name: "b.x", Source: "/b", Origin: "b", FrontmatterName: "x"},
			{Name: "c.x", Source: "/c", Origin: "c", FrontmatterName: "x"},
		}}, materialize.AgentCatalog{}, "opencode")
	if want := "`x` is declared by `.opencode/skills/a.x/SKILL.md`, `.opencode/skills/b.x/SKILL.md` and `.opencode/skills/c.x/SKILL.md`.\n"; !strings.Contains(three, want) {
		t.Errorf("three-way collision missing %q:\n%s", want, three)
	}

	// Unique declared names produce no note.
	unique := buildAssignedSkillsPromptFragment(&config.Agent{Name: "coder", Scope: "city"},
		&materialize.CityCatalog{Entries: city.Entries[3:]}, materialize.AgentCatalog{}, "opencode")
	if strings.Contains(unique, "collision") {
		t.Errorf("unique names produced a collision note:\n%s", unique)
	}
}

// TestBuildAssignedSkillsPromptFragmentOtherProvidersUnchanged pins that
// the declared-name appendix stays opencode's: for claude, codex, pi and an
// empty provider, mixed shared and agent-local catalogs render exactly the
// generic fragment, byte for byte, including agent-local shadowing,
// SKILL.md name annotations, descriptions, sections and trailer. Gemini CLI
// and MiMo Code are not pinned here: they, too, load a skill by its
// declared name, so the generic fragment may not be the one they need.
func TestBuildAssignedSkillsPromptFragmentOtherProvidersUnchanged(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.task-helper", Source: "/p/task-helper", Origin: "core", Description: "Help with tasks", FrontmatterName: "task-helper"},
			{Name: "extra.task-helper", Source: "/e/task-helper", Origin: "extra", FrontmatterName: "task-helper"},
			{Name: "plan", Source: "/c/plan", Origin: "city", Description: "Shared plan", FrontmatterName: "plan"},
			{Name: "core.legacy", Source: "/p/legacy", Origin: "core", Description: "No declared name"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "plan", Source: "/a/plan", Origin: "agent", Description: "My plan", FrontmatterName: "plan"},
			{Name: "local-dir", Source: "/a/local-dir", Origin: "agent", FrontmatterName: "local-name"},
		},
	}
	const want = "## Skills available to this session\n\n" +
		"You are `worker`. The following skills are materialized in your provider's skill directory and load automatically — you don't need to invoke anything extra.\n\n" +
		"### Assigned to you\n\n" +
		"- `plan` — My plan\n" +
		"- `local-dir` (SKILL.md name: `local-name`)\n" +
		"\n" +
		"### Shared in this scope\n\n" +
		"- `core.task-helper` (SKILL.md name: `task-helper`) — Help with tasks *(core)*\n" +
		"- `extra.task-helper` (SKILL.md name: `task-helper`) *(extra)*\n" +
		"- `core.legacy` — No declared name *(core)*\n" +
		"\n" +
		"These are discovery-time hints, not execution gates — the vendor loads every skill from the sink directory regardless of what this appendix lists.\n"
	for _, provider := range []string{"", "claude", "codex", "pi"} {
		got := buildAssignedSkillsPromptFragment(&config.Agent{Name: "worker", Scope: "city"}, city, agentCat, provider)
		if got != want {
			t.Errorf("provider %q fragment:\n%s\nwant:\n%s", provider, got, want)
		}
	}
}

func TestAppendMaterializeSkillsPreStart(t *testing.T) {
	t.Parallel()
	existing := []string{"mkdir -p .cache", "./setup.sh"}
	got := appendMaterializeSkillsPreStart(existing, "hello-world/polecat", "/worktrees/polecat-1")
	if len(got) != 3 {
		t.Fatalf("want 3 entries, got %d (%v)", len(got), got)
	}
	// User-configured entries come first (per spec: "appended ... user
	// setup runs first, materialize-skills runs last").
	if got[0] != "mkdir -p .cache" || got[1] != "./setup.sh" {
		t.Errorf("user entries reordered: %v", got)
	}
	// Final entry is the materialize-skills command with both flags
	// properly quoted.
	last := got[2]
	if !strings.Contains(last, "internal materialize-skills") {
		t.Errorf("materialize-skills command missing: %q", last)
	}
	if !strings.Contains(last, "--agent") || !strings.Contains(last, "hello-world/polecat") {
		t.Errorf("--agent flag missing: %q", last)
	}
	if !strings.Contains(last, "--workdir") || !strings.Contains(last, "/worktrees/polecat-1") {
		t.Errorf("--workdir flag missing: %q", last)
	}
	if strings.Contains(last, "--shared-catalog-snapshot") {
		t.Errorf("materialize-skills command should not carry snapshot flags: %q", last)
	}
	// gc binary reference must go through ${GC_BIN:-gc} so the runtime
	// env provides the authoritative binary path.
	if !strings.Contains(last, "${GC_BIN:-gc}") {
		t.Errorf("GC_BIN reference missing: %q", last)
	}
}

func TestSkillSnapshotFilePath(t *testing.T) {
	t.Parallel()
	got := skillSnapshotFilePath("/tmp/worktree", "repo/polecat")
	want := filepath.Join("/tmp/worktree", ".gc", "tmp", "skill-catalog-repo_polecat.b64")
	if got != want {
		t.Fatalf("skillSnapshotFilePath() = %q, want %q", got, want)
	}
}

// helpers

func mustCreateSkill(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + filepath.Base(dir) + "\ndescription: test\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func namesOf(entries []materialize.SkillEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}
