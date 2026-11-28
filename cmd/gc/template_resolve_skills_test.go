package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/runtime"
)

// TestResolveTemplateSkillsIntegration is the end-to-end regression for
// Phase 3 pass-1 Claude finding #3. It exercises step 11b of
// resolveTemplate end-to-end and asserts that:
//
//  1. Stage-2 eligible agent (tmux session, non-ACP) with
//     WorkDir == scope root → FPExtra contains skills:<name>; no
//     materialize-skills PreStart entry.
//  2. Stage-2 eligible agent with WorkDir != scope root →
//     FPExtra contains skills:<name>; PreStart ends with the
//     materialize-skills command.
//  3. ACP agent → FPExtra has no skills:*; no PreStart materialize-skills.
//  4. K8s session → FPExtra has no skills:*; no PreStart materialize-skills.
//
// Without this test, a refactor could drop or invert step 11b and the
// helper-level tests would still pass.
func TestResolveTemplateSkillsIntegration(t *testing.T) {
	cityPath := t.TempDir()
	// Minimal city.toml + pack.toml so PackSkillsDir populates and
	// the shared catalog discovery picks up skills/.
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"skills-test\"\nversion = \"0.1.0\"\nschema = 2\n"),
		0o644); err != nil {
		t.Fatal(err)
	}
	// Write a skill source that the materializer will enumerate.
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-load the city catalog by calling the real discovery path
	// against cityPath/skills.
	sharedCat, err := materialize.LoadCityCatalog(filepath.Join(cityPath, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sharedCat.Entries) != 1 || sharedCat.Entries[0].Name != "plan" {
		t.Fatalf("unexpected catalog: %+v", sharedCat)
	}

	makeParams := func(sessionProvider string) *agentBuildParams {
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
			sessionProvider: sessionProvider,
		}
	}

	cases := []struct {
		name               string
		sessionProvider    string
		agent              *config.Agent
		wantSkillsKey      bool // expect FPExtra["skills:plan"] populated
		wantMaterializeCmd bool // expect PreStart ends with materialize-skills invocation
	}{
		{
			name:               "tmux + workdir == scope root",
			sessionProvider:    "tmux",
			agent:              &config.Agent{Name: "mayor", Scope: "city", Provider: "claude"},
			wantSkillsKey:      true,
			wantMaterializeCmd: false,
		},
		{
			name:            "tmux + workdir != scope root",
			sessionProvider: "tmux",
			agent: &config.Agent{
				Name:     "polecat",
				Scope:    "city",
				Provider: "claude",
				WorkDir:  ".gc/worktrees/polecat-1",
			},
			wantSkillsKey:      true,
			wantMaterializeCmd: true,
		},
		{
			name:            "acp session ineligible",
			sessionProvider: "tmux",
			agent: &config.Agent{
				Name:     "witness",
				Scope:    "city",
				Provider: "claude",
				Session:  "acp",
			},
			wantSkillsKey:      false,
			wantMaterializeCmd: false,
		},
		{
			name:               "k8s city session ineligible",
			sessionProvider:    "k8s",
			agent:              &config.Agent{Name: "pod-worker", Scope: "city", Provider: "claude"},
			wantSkillsKey:      false,
			wantMaterializeCmd: false,
		},
	}

	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			params := makeParams(c.sessionProvider)
			tp, err := resolveTemplate(params, c.agent, c.agent.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("resolveTemplate: %v", err)
			}

			_, haveKey := tp.FPExtra["skills:plan"]
			if haveKey != c.wantSkillsKey {
				t.Errorf("FPExtra[skills:plan] present = %v, want %v; FPExtra=%+v",
					haveKey, c.wantSkillsKey, tp.FPExtra)
			}
			if haveKey {
				if tp.FPExtra["skills:plan"] == "" {
					t.Errorf("FPExtra[skills:plan] empty; want non-empty hash")
				}
			}

			foundCmd := false
			for _, entry := range tp.Hints.PreStart {
				if strings.Contains(entry, "internal materialize-skills") {
					foundCmd = true
					break
				}
			}
			if foundCmd != c.wantMaterializeCmd {
				t.Errorf("PreStart materialize-skills present = %v, want %v; PreStart=%v",
					foundCmd, c.wantMaterializeCmd, tp.Hints.PreStart)
			}
		})
	}
}

// TestResolveTemplateSkillChangesDrainOnlyAtTheStage2Boundary pins the
// skills' NextStart policy (runtime.FingerprintExtraChangePolicy) at
// resolveTemplate. A skill edit, or a skill added or removed while another
// remains, moves neither the core nor the provision hash, so it never
// drains. The stage-2 materialize-skills PreStart entry, a Restart input,
// exists only while a non-scope-root agent has a skill, so its first skill
// added or last removed moves both, and that agent drains once. A
// scope-root agent has no such entry and drains at neither.
func TestResolveTemplateSkillChangesDrainOnlyAtTheStage2Boundary(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	skillsDir := filepath.Join(cityPath, "skills")
	planDir := filepath.Join(skillsDir, "plan")
	reviewDir := filepath.Join(skillsDir, "review")
	writeSkillSource(t, reviewDir)
	catalog := func(dirs ...string) *materialize.CityCatalog {
		cat := &materialize.CityCatalog{OwnedRoots: []string{skillsDir}}
		for _, dir := range dirs {
			cat.Entries = append(cat.Entries, materialize.SkillEntry{Name: filepath.Base(dir), Source: dir, Origin: "city"})
		}
		return cat
	}
	resolve := func(t *testing.T, agent *config.Agent, cat *materialize.CityCatalog) TemplateParams {
		t.Helper()
		params := &agentBuildParams{
			cityName:        "city",
			cityPath:        cityPath,
			workspace:       &config.Workspace{Provider: "claude"},
			providers:       map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}},
			lookPath:        func(string) (string, error) { return "/bin/echo", nil },
			fs:              fsys.OSFS{},
			rigs:            []config.Rig{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			skillCatalog:    cat,
			sessionProvider: "tmux",
		}
		tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		return tp
	}
	hasMaterializePreStart := func(tp TemplateParams) bool {
		for _, entry := range tp.Hints.PreStart {
			if strings.Contains(entry, "internal materialize-skills") {
				return true
			}
		}
		return false
	}

	for _, c := range []struct {
		name     string
		agent    *config.Agent
		boundary bool // the first skill added moves core and provision
	}{
		{
			name:     "tmux + workdir != scope root",
			agent:    &config.Agent{Name: "polecat", Scope: "city", Provider: "claude", WorkDir: ".gc/worktrees/polecat-1"},
			boundary: true,
		},
		{
			name:     "tmux + workdir == scope root",
			agent:    &config.Agent{Name: "mayor", Scope: "city", Provider: "claude"},
			boundary: false,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			writeSkillSource(t, planDir)
			none := resolve(t, c.agent, catalog())
			one := resolve(t, c.agent, catalog(planDir))
			if err := os.WriteFile(filepath.Join(planDir, "SKILL.md"),
				[]byte("---\nname: plan\ndescription: test\n---\nedited body\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			edited := resolve(t, c.agent, catalog(planDir))
			two := resolve(t, c.agent, catalog(planDir, reviewDir))

			if one.FPExtra["skills:plan"] == "" || edited.FPExtra["skills:plan"] == one.FPExtra["skills:plan"] {
				t.Fatalf("FPExtra[skills:plan] one=%q edited=%q: the edit must reach the entry", one.FPExtra["skills:plan"], edited.FPExtra["skills:plan"])
			}
			if two.FPExtra["skills:review"] == "" {
				t.Fatalf("FPExtra = %+v, want a skills:review entry", two.FPExtra)
			}
			if hasMaterializePreStart(none) || hasMaterializePreStart(one) != c.boundary {
				t.Fatalf("materialize-skills PreStart with no skill = %v, with one = %v; want false, %v",
					hasMaterializePreStart(none), hasMaterializePreStart(one), c.boundary)
			}

			oneCfg := templateParamsToConfig(one)
			for _, change := range []struct {
				name string
				tp   TemplateParams
			}{
				{"an edited skill", edited},
				{"a second skill", two},
			} {
				cfg := templateParamsToConfig(change.tp)
				if got, want := runtime.CoreFingerprint(cfg), runtime.CoreFingerprint(oneCfg); got != want {
					t.Errorf("%s moved the core hash %s -> %s; skills are NextStart", change.name, want, got)
				}
				if got, want := runtime.ProvisionFingerprint(cfg), runtime.ProvisionFingerprint(oneCfg); got != want {
					t.Errorf("%s moved the provision hash %s -> %s; skills are NextStart", change.name, want, got)
				}
			}
			noneCfg := templateParamsToConfig(none)
			if got := runtime.CoreFingerprint(noneCfg) != runtime.CoreFingerprint(oneCfg); got != c.boundary {
				t.Errorf("the first skill moved the core hash = %v, want %v", got, c.boundary)
			}
			if got := runtime.ProvisionFingerprint(noneCfg) != runtime.ProvisionFingerprint(oneCfg); got != c.boundary {
				t.Errorf("the first skill moved the provision hash = %v, want %v", got, c.boundary)
			}
		})
	}
}

// TestResolveTemplateSharedCatalogSnapshotFlowsThroughFile asserts that
// resolveTemplate stages the shared skill catalog snapshot to a
// deterministic file in the workdir while leaving the materialize-skills
// PreStart command on its legacy shape. This fixes tmux env/argv
// overflow without changing the runtime fingerprint for already-running
// sessions during upgrade.
func TestResolveTemplateSharedCatalogSnapshotFlowsThroughFile(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	sharedCat := materialize.CityCatalog{
		Entries: []materialize.SkillEntry{{
			Name:   "plan",
			Source: filepath.Join(cityPath, "skills", "plan"),
			Origin: "city",
		}},
		OwnedRoots: []string{filepath.Join(cityPath, "skills")},
	}
	params := &agentBuildParams{
		cityName:              "city",
		cityPath:              cityPath,
		workspace:             &config.Workspace{Provider: "claude"},
		providers:             map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}},
		lookPath:              func(string) (string, error) { return "/bin/echo", nil },
		fs:                    fsys.OSFS{},
		rigs:                  []config.Rig{},
		beaconTime:            time.Unix(0, 0),
		beadNames:             make(map[string]string),
		stderr:                io.Discard,
		skillCatalog:          &sharedCat,
		skillCatalogFromCache: true,
		sessionProvider:       "tmux",
	}
	agent := &config.Agent{
		Name:     "polecat",
		Scope:    "city",
		Provider: "claude",
		WorkDir:  ".gc/worktrees/polecat-1",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}

	var materializeEntry string
	for _, entry := range tp.Hints.PreStart {
		if strings.Contains(entry, "internal materialize-skills") {
			materializeEntry = entry
			break
		}
	}
	if materializeEntry == "" {
		t.Fatalf("expected stage-2 PreStart materialize command, got %v", tp.Hints.PreStart)
	}
	// The snapshot must flow through a file, not the env or inline argv,
	// and the materialize-skills command must keep its pre-upgrade shape.
	if strings.Contains(materializeEntry, "--shared-catalog-snapshot ") {
		t.Errorf("materialize-skills must NOT pass snapshot inline — argv would re-inflate via shell expansion and argv limits would reappear: %q", materializeEntry)
	}
	if strings.Contains(materializeEntry, "--shared-catalog-snapshot-file") {
		t.Fatalf("materialize-skills PreStart must keep its legacy shape to avoid CoreFingerprint drift, got: %q", materializeEntry)
	}
	// Env MUST NOT carry the snapshot — that's the tmux-imsg-overflow path.
	if got := strings.TrimSpace(tp.Env[sharedSkillCatalogSnapshotEnvVar]); got != "" {
		t.Fatalf("env must not carry snapshot (causes tmux imsg overflow for large catalogs); got %d bytes", len(got))
	}
	// Verify the deterministic snapshot file was staged and round-trips.
	snapshotPath := skillSnapshotFilePath(tp.WorkDir, templateNameFor(agent, agent.QualifiedName()))
	data, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatalf("reading snapshot file %q: %v", snapshotPath, err)
	}
	decoded, err := decodeSharedCatalogSnapshot(string(data))
	if err != nil {
		t.Fatalf("decodeSharedCatalogSnapshot: %v", err)
	}
	if len(decoded.Entries) != 1 || decoded.Entries[0].Name != "plan" {
		t.Fatalf("decoded snapshot = %+v, want plan entry", decoded)
	}
}

func TestResolveTemplateSharedCatalogSnapshotKeepsConfigHashStableAcrossCacheTransitions(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	sharedCat := materialize.CityCatalog{
		Entries: []materialize.SkillEntry{{
			Name:   "plan",
			Source: filepath.Join(cityPath, "skills", "plan"),
			Origin: "city",
		}},
		OwnedRoots: []string{filepath.Join(cityPath, "skills")},
	}
	makeParams := func(fromCache bool) *agentBuildParams {
		return &agentBuildParams{
			cityName:              "city",
			cityPath:              cityPath,
			workspace:             &config.Workspace{Provider: "claude"},
			providers:             map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}},
			lookPath:              func(string) (string, error) { return "/bin/echo", nil },
			fs:                    fsys.OSFS{},
			rigs:                  []config.Rig{},
			beaconTime:            time.Unix(0, 0),
			beadNames:             make(map[string]string),
			stderr:                io.Discard,
			skillCatalog:          &sharedCat,
			skillCatalogFromCache: fromCache,
			sessionProvider:       "tmux",
		}
	}
	agent := &config.Agent{
		Name:     "polecat",
		Scope:    "city",
		Provider: "claude",
		WorkDir:  ".gc/worktrees/polecat-1",
	}

	tpFresh, err := resolveTemplate(makeParams(false), agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate fresh: %v", err)
	}
	tpCached, err := resolveTemplate(makeParams(true), agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate cached: %v", err)
	}

	if got, want := canonicalConfigHash(tpCached, nil), canonicalConfigHash(tpFresh, nil); got != want {
		t.Fatalf("canonicalConfigHash differs across fresh/cache transitions: fresh=%s cached=%s\nfresh prestart=%v\ncached prestart=%v", want, got, tpFresh.Hints.PreStart, tpCached.Hints.PreStart)
	}
}

// TestResolveTemplateSharedCatalogSnapshotEnvIsAbsent verifies the
// post-fix invariant: the GC_SHARED_SKILL_CATALOG_SNAPSHOT env var is
// NEVER populated by resolveTemplate. The replacement path writes the
// snapshot to a workdir-local file while leaving the materialize-skills
// PreStart command unchanged.
func TestResolveTemplateSharedCatalogSnapshotEnvIsAbsent(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	sharedCat := materialize.CityCatalog{
		Entries: []materialize.SkillEntry{{
			Name:   "plan",
			Source: filepath.Join(cityPath, "skills", "plan"),
			Origin: "city",
		}},
		OwnedRoots: []string{filepath.Join(cityPath, "skills")},
	}
	params := &agentBuildParams{
		cityName:        "city",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Provider: "claude"},
		providers:       map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}},
		lookPath:        func(string) (string, error) { return "/bin/echo", nil },
		fs:              fsys.OSFS{},
		rigs:            []config.Rig{},
		beaconTime:      time.Unix(0, 0),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
		skillCatalog:    &sharedCat,
		sessionProvider: "tmux",
	}
	agent := &config.Agent{
		Name:     "polecat",
		Scope:    "city",
		Provider: "claude",
		WorkDir:  ".gc/worktrees/polecat-1",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if got := strings.TrimSpace(tp.Env[sharedSkillCatalogSnapshotEnvVar]); got != "" {
		t.Fatalf("env var %s must be empty (blob flows via file, not env): got %d bytes", sharedSkillCatalogSnapshotEnvVar, len(got))
	}
	for _, entry := range tp.Hints.PreStart {
		if strings.Contains(entry, "--shared-catalog-snapshot-file") {
			t.Fatalf("prestart must not grow a snapshot-file flag: %q", entry)
		}
	}
	// CoreFingerprint comparison becomes trivial once the env var is always
	// absent and the pre-start command shape is stable — keep a smoke check
	// that resolveTemplate produces a deterministic fingerprint.
	fp1 := runtime.CoreFingerprint(templateParamsToConfig(tp))
	fp2 := runtime.CoreFingerprint(templateParamsToConfig(tp))
	if fp1 != fp2 {
		t.Fatalf("CoreFingerprint non-deterministic: %s vs %s", fp1, fp2)
	}
}

func TestResolveTemplateRemovesStaleSharedCatalogSnapshotFileWhenCatalogUnavailable(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	agentSkillsDir := filepath.Join(cityPath, "agent-skills")
	writeSkillSource(t, filepath.Join(agentSkillsDir, "private"))
	sharedCat := materialize.CityCatalog{
		Entries: []materialize.SkillEntry{{
			Name:   "plan",
			Source: filepath.Join(cityPath, "skills", "plan"),
			Origin: "city",
		}},
		OwnedRoots: []string{filepath.Join(cityPath, "skills")},
	}
	makeParams := func(cat *materialize.CityCatalog) *agentBuildParams {
		return &agentBuildParams{
			cityName:        "city",
			cityPath:        cityPath,
			workspace:       &config.Workspace{Provider: "claude"},
			providers:       map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}},
			lookPath:        func(string) (string, error) { return "/bin/echo", nil },
			fs:              fsys.OSFS{},
			rigs:            []config.Rig{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
			skillCatalog:    cat,
			sessionProvider: "tmux",
		}
	}
	agent := &config.Agent{
		Name:      "polecat",
		Scope:     "city",
		Provider:  "claude",
		WorkDir:   ".gc/worktrees/polecat-1",
		SkillsDir: agentSkillsDir,
	}

	tp, err := resolveTemplate(makeParams(&sharedCat), agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate initial: %v", err)
	}
	snapshotPath := skillSnapshotFilePath(tp.WorkDir, templateNameFor(agent, agent.QualifiedName()))
	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("expected staged snapshot file at %q: %v", snapshotPath, err)
	}

	tp2, err := resolveTemplate(makeParams(nil), agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate without catalog: %v", err)
	}
	if _, err := os.Stat(snapshotPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale snapshot file to be removed, stat err=%v", err)
	}
	foundCmd := false
	for _, entry := range tp2.Hints.PreStart {
		if strings.Contains(entry, "internal materialize-skills") {
			foundCmd = true
			break
		}
	}
	if !foundCmd {
		t.Fatalf("expected materialize-skills prestart to remain for agent-local skills, got %v", tp2.Hints.PreStart)
	}
}

// TestResolveTemplateAppendsAssignedSkillsPrompt verifies that the
// assigned-skills appendix lands at the tail of the rendered prompt
// for every stage-1-eligible agent with a vendor sink (by default).
// Opt-out via InjectAssignedSkills = &false is honored.
func TestResolveTemplateAppendsAssignedSkillsPrompt(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"s\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(cityPath, "skills", "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: Plan the work\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sharedCat, err := materialize.LoadCityCatalog(filepath.Join(cityPath, "skills"))
	if err != nil {
		t.Fatal(err)
	}

	buildParams := func() *agentBuildParams {
		return &agentBuildParams{
			cityName:  "city",
			cityPath:  cityPath,
			workspace: &config.Workspace{Provider: "claude"},
			providers: map[string]config.ProviderSpec{
				"claude": {Command: "echo", PromptMode: "none"},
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

	t.Run("default inject", func(t *testing.T) {
		a := &config.Agent{Name: "mayor", Scope: "city", Provider: "claude"}
		tp, err := resolveTemplate(buildParams(), a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range []string{
			"## Skills available to this session",
			"`plan` — Plan the work",
		} {
			if !strings.Contains(tp.Prompt, needle) {
				t.Errorf("prompt missing %q:\n%s", needle, tp.Prompt)
			}
		}
	})

	t.Run("opt out", func(t *testing.T) {
		no := false
		a := &config.Agent{Name: "quiet", Scope: "city", Provider: "claude", InjectAssignedSkills: &no}
		tp, err := resolveTemplate(buildParams(), a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("opt-out agent got the appendix anyway:\n%s", tp.Prompt)
		}
	})

	t.Run("no sink skipped", func(t *testing.T) {
		// provider=copilot has no vendor sink → no appendix
		params := buildParams()
		params.providers["copilot"] = config.ProviderSpec{Command: "echo", PromptMode: "none"}
		a := &config.Agent{Name: "sinkless", Scope: "city", Provider: "copilot"}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("sinkless agent got the appendix:\n%s", tp.Prompt)
		}
	})

	// Runtime gating — pass-1 Codex review regression. The appendix
	// must NOT fire for agents whose runtime can't deliver the skills,
	// otherwise the prompt lies ("skills are materialized and load
	// automatically") to an agent whose sink is never populated.
	t.Run("k8s city session skipped", func(t *testing.T) {
		params := buildParams()
		params.sessionProvider = "k8s"
		a := &config.Agent{Name: "pod-worker", Scope: "city", Provider: "claude"}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("k8s session got the appendix despite materialization not reaching it:\n%s", tp.Prompt)
		}
	})

	t.Run("acp agent skipped", func(t *testing.T) {
		// Give the provider ACP support so resolveTemplate accepts
		// session = "acp"; the materialization gate is what should
		// reject it.
		params := buildParams()
		params.providers["claude"] = config.ProviderSpec{Command: "echo", PromptMode: "none", SupportsACP: boolPtr(true)}
		a := &config.Agent{Name: "witness", Scope: "city", Provider: "claude", Session: "acp"}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("acp agent got the appendix despite stage-1/stage-2 ineligibility:\n%s", tp.Prompt)
		}
	})

	t.Run("subprocess workdir differs skipped", func(t *testing.T) {
		// subprocess is stage-1-eligible (host scope root is
		// reachable) but NOT stage-2-eligible (no PreStart execution).
		// When WorkDir != scope root, stage 1 delivers to the scope
		// root but not the workdir, and stage 2 doesn't run — so the
		// agent's workdir sink stays empty. No appendix.
		params := buildParams()
		params.sessionProvider = "subprocess"
		a := &config.Agent{
			Name:     "sub",
			Scope:    "city",
			Provider: "claude",
			WorkDir:  ".gc/worktrees/sub-1",
		}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("subprocess worktree session got the appendix despite stage-2 ineligibility:\n%s", tp.Prompt)
		}
	})

	t.Run("subprocess workdir at scope root gets appendix", func(t *testing.T) {
		// Same subprocess runtime, but WorkDir is the scope root —
		// stage 1 delivers directly to the workdir-equivalent sink.
		params := buildParams()
		params.sessionProvider = "subprocess"
		a := &config.Agent{Name: "sub", Scope: "city", Provider: "claude"}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(tp.Prompt, "Skills available to this session") {
			t.Errorf("subprocess@scope-root should get the appendix:\n%s", tp.Prompt)
		}
	})

	// #8501: an opencode 1.x session registers each skill under its
	// SKILL.md frontmatter name, so the appendix's primary token must be
	// the declared name — not the binding-prefixed catalog name the sink
	// directory uses — with the directory ID and file labeled for tools
	// that key skills by directory instead, and guidance that never
	// claims automatic body loading.
	t.Run("opencode lists the declared name", func(t *testing.T) {
		cityPath := t.TempDir()
		writeTemplateResolveCityConfig(t, cityPath, "file")
		if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
			[]byte("[pack]\nname = \"s\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		packDir := t.TempDir()
		skillsDir := filepath.Join(packDir, "skills")
		skillDir := filepath.Join(skillsDir, "task-helper")
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
			[]byte("---\nname: task-helper\ndescription: Helps with tasks\n---\nbody\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sharedCat, err := materialize.LoadCityCatalog("", config.DiscoveredSkillCatalog{
			SourceDir:   skillsDir,
			PackDir:     packDir,
			PackName:    "core",
			BindingName: "core",
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(sharedCat.Entries) != 1 || sharedCat.Entries[0].Name != "core.task-helper" {
			t.Fatalf("catalog entries = %+v, want one entry named core.task-helper", sharedCat.Entries)
		}
		params := &agentBuildParams{
			cityName:  "city",
			cityPath:  cityPath,
			workspace: &config.Workspace{Provider: "opencode"},
			providers: map[string]config.ProviderSpec{
				"opencode": {Command: "echo", PromptMode: "none"},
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
		a := &config.Agent{Name: "worker", Scope: "city", Provider: "opencode"}
		tp, err := resolveTemplate(params, a, a.QualifiedName(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range []string{
			"- `task-helper` (directory ID `core.task-helper`; file `.opencode/skills/core.task-helper/SKILL.md`) — Helps with tasks *(core)*",
			"name declared in the skill's SKILL.md",
			"when the tool lists directory IDs instead, use the labeled directory ID",
			"read the listed SKILL.md rather than retrying an unregistered name",
		} {
			if !strings.Contains(tp.Prompt, needle) {
				t.Errorf("opencode prompt missing %q:\n%s", needle, tp.Prompt)
			}
		}
		if strings.Contains(tp.Prompt, "load automatically") {
			t.Errorf("opencode prompt must not claim automatic body loading:\n%s", tp.Prompt)
		}
		if strings.Contains(tp.Prompt, "(SKILL.md name: `task-helper`)") {
			t.Errorf("opencode prompt keeps the non-opencode annotation shape:\n%s", tp.Prompt)
		}
	})
}

// TestResolveTemplatePoolInstanceMaterializeUsesTemplateName is the
// v0.15.1-rc1 → rc2 regression. Pool instances (especially namepool-
// themed ones like polecat → furiosa) must route the stage-2 PreStart
// `gc internal materialize-skills --agent` flag at the TEMPLATE's
// qualified name, not the instance's. The materialize-skills command
// resolves the agent via resolveAgentIdentity, which cannot map a
// namepool member (`rig/furiosa`) back to its template (`rig/polecat`)
// — it treats `rig/furiosa` as an unknown agent and exits with code 1,
// failing pre_start[1] on every polecat start in tier C. See
// TestGastown_PolecatImplementsRefineryMerges.
func TestResolveTemplatePoolInstanceMaterializeUsesTemplateName(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"s\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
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

	// Namepool-themed instance: template is "rig/polecat" (PoolName),
	// concrete instance name is "furiosa", Dir="rig".
	// WorkDir != scope root so stage-2 PreStart injection fires.
	instance := &config.Agent{
		Name:     "furiosa",
		Dir:      "rig",
		Scope:    "rig",
		Provider: "claude",
		WorkDir:  ".gc/worktrees/rig/polecats/furiosa",
		PoolName: "rig/polecat",
	}

	params := &agentBuildParams{
		cityName:  "city",
		cityPath:  cityPath,
		workspace: &config.Workspace{Provider: "claude"},
		providers: map[string]config.ProviderSpec{
			"claude": {Command: "echo", PromptMode: "none"},
		},
		lookPath:        func(string) (string, error) { return "/bin/echo", nil },
		fs:              fsys.OSFS{},
		rigs:            []config.Rig{{Name: "rig", Path: filepath.Join(cityPath, "rig")}},
		beaconTime:      time.Unix(0, 0),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
		skillCatalog:    &sharedCat,
		sessionProvider: "tmux",
	}

	tp, err := resolveTemplate(params, instance, instance.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}

	var materializeCmd string
	for _, entry := range tp.Hints.PreStart {
		if strings.Contains(entry, "internal materialize-skills") {
			materializeCmd = entry
			break
		}
	}
	if materializeCmd == "" {
		t.Fatalf("expected stage-2 materialize-skills PreStart entry; PreStart=%v", tp.Hints.PreStart)
	}

	// The --agent flag must carry the TEMPLATE qualified name, not the
	// instance. `gc internal materialize-skills --agent rig/furiosa`
	// exits 1 with "unknown agent" because resolveAgentIdentity can't
	// walk a namepool member back to its pool template.
	// shellquote.Join emits bare (unquoted) tokens when no escaping is
	// needed, so match on the raw substring after --agent.
	if !strings.Contains(materializeCmd, "--agent rig/polecat") {
		t.Errorf("materialize-skills --agent flag should carry template name rig/polecat; got: %q", materializeCmd)
	}
	if strings.Contains(materializeCmd, "--agent rig/furiosa") {
		t.Errorf("materialize-skills --agent flag must NOT carry namepool instance name rig/furiosa; got: %q", materializeCmd)
	}

	// Non-pool singleton: cfgAgent.PoolName is empty, so the cmd carries
	// the agent's own qualified name. Guards against over-correction
	// where templateNameFor's fallback breaks non-pool cases.
	singleton := &config.Agent{
		Name:     "mayor",
		Scope:    "city",
		Provider: "claude",
		WorkDir:  ".gc/agents/mayor",
	}
	tp2, err := resolveTemplate(params, singleton, singleton.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate singleton: %v", err)
	}
	var singletonCmd string
	for _, entry := range tp2.Hints.PreStart {
		if strings.Contains(entry, "internal materialize-skills") {
			singletonCmd = entry
			break
		}
	}
	if singletonCmd != "" && !strings.Contains(singletonCmd, "--agent mayor") {
		t.Errorf("singleton materialize-skills should carry own qualified name mayor; got: %q", singletonCmd)
	}
}

// TestResolveTemplateNamedSessionMaterializeUsesTemplateName mirrors the
// pool-instance regression for [[named_session]] entries. A named_session
// expands a template agent under a session-specific qualifiedName
// (e.g. template "rig/crew" → session "rig/utz"). materialize-skills
// resolves the template via resolveAgentIdentity, which has no mapping
// from "rig/utz" back to "rig/crew" — so pre_start[1] fails on every
// named-session start (utz/frito/dorito in city_hy). Skills are
// per-template; all sessions sharing a template share the catalog.
func TestResolveTemplateNamedSessionMaterializeUsesTemplateName(t *testing.T) {
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"),
		[]byte("[pack]\nname = \"s\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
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

	// Template agent — Name="crew", Dir="rig". The named_session shares
	// this config under qualifiedName "rig/utz". WorkDir != scope root
	// so the stage-2 PreStart entry fires.
	template := &config.Agent{
		Name:     "crew",
		Dir:      "rig",
		Scope:    "rig",
		Provider: "claude",
		WorkDir:  ".gc/worktrees/rig/utz",
	}

	params := &agentBuildParams{
		cityName:  "city",
		cityPath:  cityPath,
		workspace: &config.Workspace{Provider: "claude"},
		providers: map[string]config.ProviderSpec{
			"claude": {Command: "echo", PromptMode: "none"},
		},
		lookPath:        func(string) (string, error) { return "/bin/echo", nil },
		fs:              fsys.OSFS{},
		rigs:            []config.Rig{{Name: "rig", Path: filepath.Join(cityPath, "rig")}},
		beaconTime:      time.Unix(0, 0),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
		skillCatalog:    &sharedCat,
		sessionProvider: "tmux",
	}

	tp, err := resolveTemplate(params, template, "rig/utz", nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}

	var materializeCmd string
	for _, entry := range tp.Hints.PreStart {
		if strings.Contains(entry, "internal materialize-skills") {
			materializeCmd = entry
			break
		}
	}
	if materializeCmd == "" {
		t.Fatalf("expected stage-2 materialize-skills PreStart entry; PreStart=%v", tp.Hints.PreStart)
	}

	if !strings.Contains(materializeCmd, "--agent rig/crew") {
		t.Errorf("materialize-skills --agent flag should carry template name rig/crew; got: %q", materializeCmd)
	}
	if strings.Contains(materializeCmd, "--agent rig/utz") {
		t.Errorf("materialize-skills --agent flag must NOT carry named_session identity rig/utz; got: %q", materializeCmd)
	}
}

// importedFrontmatterSkillFixture loads a real city catalog holding one
// skill imported under binding "core" whose SKILL.md declares
// `name: gc-work`, so its catalog name core.gc-work differs from the name a
// frontmatter-keyed provider loads it by (#8501).
func importedFrontmatterSkillFixture(t *testing.T) (string, materialize.CityCatalog) {
	t.Helper()
	t.Setenv("GC_HOME", t.TempDir())
	cityPath := t.TempDir()
	writeTemplateResolveCityConfig(t, cityPath, "file")
	packDir := t.TempDir()
	skillsDir := filepath.Join(packDir, "skills")
	skillDir := filepath.Join(skillsDir, "gc-work")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: gc-work\ndescription: Working with beads\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := materialize.LoadCityCatalog("", config.DiscoveredSkillCatalog{
		SourceDir:   skillsDir,
		PackDir:     packDir,
		PackName:    "core",
		BindingName: "core",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 1 || cat.Entries[0].Name != "core.gc-work" {
		t.Fatalf("catalog entries = %+v, want one entry named core.gc-work", cat.Entries)
	}
	return cityPath, cat
}

// skillAppendixAgents covers both skill delivery shapes: a scope-root
// agent materialized by the supervisor, and a stage-2 agent whose
// worktree gets a materialize-skills PreStart entry.
var skillAppendixAgents = []struct {
	name         string
	agent        config.Agent
	wantPreStart bool
}{
	{"scope root", config.Agent{Name: "worker", Scope: "city", Provider: "claude"}, false},
	{"stage-2 workdir", config.Agent{Name: "builder", Scope: "city", Provider: "claude", WorkDir: ".gc/worktrees/builder-1"}, true},
}

func resolveSkillAppendixTemplate(t *testing.T, cityPath string, cat *materialize.CityCatalog, agent config.Agent) TemplateParams {
	t.Helper()
	params := &agentBuildParams{
		cityName:        "city",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Provider: "claude"},
		providers:       map[string]config.ProviderSpec{"claude": {Command: "echo", PromptMode: "none"}},
		lookPath:        func(string) (string, error) { return "/bin/echo", nil },
		fs:              fsys.OSFS{},
		rigs:            []config.Rig{},
		beaconTime:      time.Unix(0, 0),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
		skillCatalog:    cat,
		sessionProvider: "tmux",
	}
	tp, err := resolveTemplate(params, &agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	return tp
}

// TestResolveTemplateAppendixShowsImportedSkillFrontmatterName pins that
// the skills appendix names an imported skill by both its catalog name
// and the SKILL.md name a frontmatter-keyed provider loads it by.
func TestResolveTemplateAppendixShowsImportedSkillFrontmatterName(t *testing.T) {
	cityPath, cat := importedFrontmatterSkillFixture(t)
	const want = "- `core.gc-work` (SKILL.md name: `gc-work`) — Working with beads *(core)*\n"
	for _, c := range skillAppendixAgents {
		t.Run(c.name, func(t *testing.T) {
			tp := resolveSkillAppendixTemplate(t, cityPath, &cat, c.agent)
			if !strings.Contains(tp.Prompt, want) {
				t.Errorf("prompt missing %q:\n%s", want, tp.Prompt)
			}
		})
	}
}

// TestResolveTemplateFrontmatterNameAnnotationKeepsFingerprints pins that
// the SKILL.md name annotation changes only the rendered prompt: the
// qualified skill fingerprint keys, PreStart commands and runtime core,
// provision and launch hashes match a catalog without display names.
func TestResolveTemplateFrontmatterNameAnnotationKeepsFingerprints(t *testing.T) {
	cityPath, cat := importedFrontmatterSkillFixture(t)
	cleared := cat
	cleared.Entries = append([]materialize.SkillEntry(nil), cat.Entries...)
	for i := range cleared.Entries {
		cleared.Entries[i].FrontmatterName = ""
	}
	for _, c := range skillAppendixAgents {
		t.Run(c.name, func(t *testing.T) {
			annotated := resolveSkillAppendixTemplate(t, cityPath, &cat, c.agent)
			plain := resolveSkillAppendixTemplate(t, cityPath, &cleared, c.agent)

			if !strings.Contains(annotated.Prompt, "(SKILL.md name: `gc-work`)") {
				t.Fatalf("prompt missing the SKILL.md name annotation:\n%s", annotated.Prompt)
			}
			if strings.Contains(plain.Prompt, "SKILL.md name") {
				t.Fatalf("catalog without display names still annotated:\n%s", plain.Prompt)
			}
			if annotated.FPExtra["skills:core.gc-work"] == "" {
				t.Errorf("FPExtra = %+v, want a skills:core.gc-work entry", annotated.FPExtra)
			}
			if _, ok := annotated.FPExtra["skills:gc-work"]; ok {
				t.Errorf("FPExtra = %+v keys the skill by its SKILL.md name", annotated.FPExtra)
			}
			if !reflect.DeepEqual(annotated.FPExtra, plain.FPExtra) {
				t.Errorf("FPExtra annotated = %+v, plain = %+v", annotated.FPExtra, plain.FPExtra)
			}
			hasPreStart := slices.ContainsFunc(annotated.Hints.PreStart, func(entry string) bool {
				return strings.Contains(entry, "internal materialize-skills")
			})
			if hasPreStart != c.wantPreStart {
				t.Errorf("materialize-skills PreStart = %v, want %v: %v", hasPreStart, c.wantPreStart, annotated.Hints.PreStart)
			}
			if !slices.Equal(annotated.Hints.PreStart, plain.Hints.PreStart) {
				t.Errorf("PreStart annotated = %v, plain = %v", annotated.Hints.PreStart, plain.Hints.PreStart)
			}
			annotatedCfg, plainCfg := templateParamsToConfig(annotated), templateParamsToConfig(plain)
			for _, h := range []struct {
				name string
				fn   func(runtime.Config) string
			}{
				{"core", runtime.CoreFingerprint},
				{"provision", runtime.ProvisionFingerprint},
				{"launch", runtime.LaunchFingerprint},
			} {
				if got, want := h.fn(annotatedCfg), h.fn(plainCfg); got != want {
					t.Errorf("%s fingerprint annotated = %s, plain = %s", h.name, got, want)
				}
			}
		})
	}
}
