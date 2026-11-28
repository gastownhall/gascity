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
	got := buildAssignedSkillsPromptFragment(a, city, agentCat, "claude")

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
	if got := buildAssignedSkillsPromptFragment(a, nil, materialize.AgentCatalog{}, "claude"); got != "" {
		t.Errorf("empty inputs should return empty fragment, got: %q", got)
	}
	// City-only (no agent-local) still renders, just without the Assigned section.
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "gc-work", Source: "/x", Origin: "core", Description: "Work stuff"},
		},
	}
	got := buildAssignedSkillsPromptFragment(a, city, materialize.AgentCatalog{}, "claude")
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
	got := buildAssignedSkillsPromptFragment(a, nil, agentCat, "claude")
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
	got := buildAssignedSkillsPromptFragment(a, city, materialize.AgentCatalog{}, "claude")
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
	got := buildAssignedSkillsPromptFragment(&config.Agent{Name: "worker", Scope: "city"}, city, agentCat, "claude")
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
		materialize.AgentCatalog{Entries: entries(false)[:2]},
		"claude")
	want := buildAssignedSkillsPromptFragment(a,
		&materialize.CityCatalog{Entries: entries(true)},
		materialize.AgentCatalog{Entries: entries(true)[:2]},
		"claude")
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
		materialize.AgentCatalog{},
		"claude")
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
// bullet grammar (#8501 AC-2): the declared SKILL.md name is the
// primary token, the directory ID and materialized file are labeled
// when they differ, a matching name keeps the plain shared bullet, and
// an entry with no declared name — including one decoded from an older
// catalog snapshot written before the field existed — is identified by
// its file and never advertised under a directory token.
func TestBuildAssignedSkillsPromptFragmentOpencodeNames(t *testing.T) {
	t.Parallel()
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.task-helper", Source: "/x", Origin: "core", Description: "Helps with tasks", FrontmatterName: "task-helper"},
			{Name: "plan", Source: "/p", Origin: "city", Description: "Plan the work", FrontmatterName: "plan"},
			{Name: "ops.bare", Source: "/y", Origin: "ops"}, // no declared name: pre-field snapshot shape
		},
	}
	a := &config.Agent{Name: "worker", Scope: "city"}
	got := buildAssignedSkillsPromptFragment(a, city, materialize.AgentCatalog{}, "opencode")
	for _, want := range []string{
		"- `task-helper` (directory ID `core.task-helper`; file `.opencode/skills/core.task-helper/SKILL.md`) — Helps with tasks *(core)*\n",
		"- `plan` — Plan the work *(city)*\n",
		"- `.opencode/skills/ops.bare/SKILL.md` (no declared invocation name in its SKILL.md) *(ops)*\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("opencode fragment missing %q:\n%s", want, got)
		}
	}
	for _, banned := range []string{
		"load automatically",
		"(SKILL.md name:",
		"- `core.task-helper`",
		"- `ops.bare`",
	} {
		if strings.Contains(got, banned) {
			t.Errorf("opencode fragment must not contain %q:\n%s", banned, got)
		}
	}

	// Assigned-section entries use the same grammar without origin tags.
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "local-dir", Source: "/a", Origin: "agent", Description: "Local skill", FrontmatterName: "local-name"},
		},
	}
	got = buildAssignedSkillsPromptFragment(a, &materialize.CityCatalog{}, agentCat, "opencode")
	if !strings.Contains(got, "- `local-name` (directory ID `local-dir`; file `.opencode/skills/local-dir/SKILL.md`) — Local skill\n") {
		t.Errorf("assigned opencode bullet wrong:\n%s", got)
	}
}

// TestBuildAssignedSkillsPromptFragmentOpencodeCollisions pins the
// #8501 AC-3 contract: when visible entries in one opencode appendix
// share a declared name across different binding-qualified
// directories, every colliding bullet carries its distinct file path
// and origin, and exactly one sorted note directs the agent to the
// files without claiming a registration winner.
func TestBuildAssignedSkillsPromptFragmentOpencodeCollisions(t *testing.T) {
	t.Parallel()
	a := &config.Agent{Name: "worker", Scope: "city"}
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.dup", Source: "/x", Origin: "core", Description: "Core dup", FrontmatterName: "dup"},
			{Name: "ops.dup", Source: "/y", Origin: "ops", FrontmatterName: "dup"},
			{Name: "core.unique", Source: "/u", Origin: "core", FrontmatterName: "unique"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			// Directory name equals its declared name; colliding with the
			// shared entries still labels its file.
			{Name: "dup", Source: "/l", Origin: "agent", FrontmatterName: "dup"},
			{Name: "zeta", Source: "/z", Origin: "agent", FrontmatterName: "zeta"},
		},
	}
	got := buildAssignedSkillsPromptFragment(a, city, agentCat, "opencode")
	for _, want := range []string{
		"- `dup` (directory ID `core.dup`; file `.opencode/skills/core.dup/SKILL.md`) — Core dup *(core)*\n",
		"- `dup` (directory ID `ops.dup`; file `.opencode/skills/ops.dup/SKILL.md`) *(ops)*\n",
		"- `dup` (file `.opencode/skills/dup/SKILL.md`)\n",
		"- `unique` (directory ID `core.unique`; file `.opencode/skills/core.unique/SKILL.md`) *(core)*\n",
		"- `zeta`\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("opencode fragment missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "more than one skill above declares"); n != 1 {
		t.Fatalf("collision note appears %d times, want exactly 1:\n%s", n, got)
	}
	note := "- `dup`: `.opencode/skills/core.dup/SKILL.md` *(core)*, `.opencode/skills/dup/SKILL.md` *(agent)*, `.opencode/skills/ops.dup/SKILL.md` *(ops)*\n"
	if !strings.Contains(got, note) {
		t.Errorf("collision note missing sorted path list %q:\n%s", note, got)
	}

	// No note when every visible declared name is unique.
	uniqueCity := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.one", Source: "/1", Origin: "core", FrontmatterName: "one"},
		},
	}
	uniqueAgent := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{{Name: "two", Source: "/2", Origin: "agent", FrontmatterName: "two"}},
	}
	if got := buildAssignedSkillsPromptFragment(a, uniqueCity, uniqueAgent, "opencode"); strings.Contains(got, "more than one skill above declares") {
		t.Errorf("unique names produced a collision note:\n%s", got)
	}

	// Catalog-name shadowing already removed the shared entry from view,
	// so it cannot collide with the agent-local replacement.
	shadowCity := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "plan", Source: "/p", Origin: "city", FrontmatterName: "dup"},
		},
	}
	shadowAgent := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{{Name: "plan", Source: "/q", Origin: "agent", FrontmatterName: "dup"}},
	}
	if got := buildAssignedSkillsPromptFragment(a, shadowCity, shadowAgent, "opencode"); strings.Contains(got, "more than one skill above declares") {
		t.Errorf("shadowed shared entry still counted as a collision:\n%s", got)
	}

	// Several duplicate names land in ONE note, sorted by name.
	multiCity := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "core.b1", Source: "/b1", Origin: "core", FrontmatterName: "beta"},
			{Name: "ops.b2", Source: "/b2", Origin: "ops", FrontmatterName: "beta"},
			{Name: "core.a1", Source: "/a1", Origin: "core", FrontmatterName: "alpha"},
			{Name: "ops.a2", Source: "/a2", Origin: "ops", FrontmatterName: "alpha"},
		},
	}
	multi := buildAssignedSkillsPromptFragment(a, multiCity, materialize.AgentCatalog{}, "opencode")
	if n := strings.Count(multi, "more than one skill above declares"); n != 1 {
		t.Fatalf("two duplicate names produced %d notes, want 1:\n%s", n, multi)
	}
	alpha := strings.Index(multi, "- `alpha`:")
	beta := strings.Index(multi, "- `beta`:")
	if alpha < 0 || beta < 0 || alpha > beta {
		t.Errorf("collision note names not sorted alpha before beta:\n%s", multi)
	}
}

// TestBuildAssignedSkillsPromptFragmentOtherProvidersUnchanged pins the
// full fragment bytes for every non-opencode provider family (#8501
// AC-4): the opencode-only rendering must not leak into the fragments
// other providers serve. The golden literal is the pre-#8501 rendering —
// header, automatic-loading intro, partitioned bullets (including the
// frontmatter-name annotation, catalog-name shadowing, and the
// no-description bullet shape), and the vendor-loads-everything trailer —
// so any byte change to a non-opencode fragment fails here, and every
// listed family must produce the identical bytes.
func TestBuildAssignedSkillsPromptFragmentOtherProvidersUnchanged(t *testing.T) {
	t.Parallel()
	a := &config.Agent{Name: "worker", Scope: "city"}
	city := &materialize.CityCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "code-review", Source: "/x", Origin: "city", Description: "Review pull requests"},
			{Name: "core.gc-work", Source: "/y", Origin: "core", Description: "Working with beads", FrontmatterName: "gc-work"},
			// Shadowed by the agent-local "planning" below — must not render.
			{Name: "planning", Source: "/z", Origin: "city", Description: "Shadowed shared planning"},
			{Name: "ops.bare", Source: "/w", Origin: "ops"},
		},
	}
	agentCat := materialize.AgentCatalog{
		Entries: []materialize.SkillEntry{
			{Name: "local-dir", Source: "/a", Origin: "agent", Description: "Local skill", FrontmatterName: "local-name"},
			{Name: "planning", Source: "/b", Origin: "agent", Description: "Override"},
		},
	}
	want := "## Skills available to this session\n\n" +
		"You are `worker`. The following skills are materialized in your provider's skill directory and load automatically — you don't need to invoke anything extra.\n\n" +
		"### Assigned to you\n\n" +
		"- `local-dir` (SKILL.md name: `local-name`) — Local skill\n" +
		"- `planning` — Override\n" +
		"\n" +
		"### Shared in this scope\n\n" +
		"- `code-review` — Review pull requests *(city)*\n" +
		"- `core.gc-work` (SKILL.md name: `gc-work`) — Working with beads *(core)*\n" +
		"- `ops.bare` *(ops)*\n" +
		"\n" +
		"These are discovery-time hints, not execution gates — the vendor loads every skill from the sink directory regardless of what this appendix lists.\n"

	for _, family := range []string{"claude", "codex", "gemini", "mimocode", "pi"} {
		got := buildAssignedSkillsPromptFragment(a, city, agentCat, family)
		if got != want {
			t.Errorf("family %q fragment changed:\ngot:\n%s\nwant:\n%s", family, got, want)
			continue
		}
		for _, banned := range []string{
			"directory ID",
			"declared name",
			"no declared invocation name",
			"more than one skill above declares",
			".opencode/skills",
		} {
			if strings.Contains(got, banned) {
				t.Errorf("family %q fragment leaked opencode-only text %q:\n%s", family, banned, got)
			}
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
