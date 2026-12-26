package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// stubDoctorSessionStore points the doctor's session-store reads at an
// in-memory store holding one live session bead per metadata map.
func stubDoctorSessionStore(t *testing.T, sessions ...map[string]string) {
	t.Helper()
	store := beads.NewMemStore()
	oldOpen := openSessionProviderStore
	t.Cleanup(func() { openSessionProviderStore = oldOpen })
	openSessionProviderStore = func(string) (beads.Store, error) { return store, nil }
	for _, meta := range sessions {
		if _, err := store.Create(beads.Bead{
			Title:    meta["session_name"],
			Type:     sessionBeadType,
			Labels:   []string{sessionBeadLabel},
			Metadata: meta,
		}); err != nil {
			t.Fatalf("create session bead %s: %v", meta["session_name"], err)
		}
	}
}

func missingSinkCandidateNames(cands []doctor.SkillMissingSinkCandidate) map[string]doctor.SkillMissingSinkCandidate {
	out := make(map[string]doctor.SkillMissingSinkCandidate, len(cands))
	for _, c := range cands {
		out[c.SessionName] = c
	}
	return out
}

// TestDoctorSkillMissingSinkCandidatesResolveRigPoolInstance asserts a
// session's originating agent is found from its template, not by comparing
// the persisted concrete agent name (a qualified pool instance such as
// "myrig/worker-1") against the bare configured agent name.
func TestDoctorSkillMissingSinkCandidatesResolveRigPoolInstance(t *testing.T) {
	city := t.TempDir()
	rigPath := filepath.Join(city, "myrig")
	worktree := filepath.Join(t.TempDir(), "wt")
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "myrig", Path: rigPath}},
		Agents: []config.Agent{{Name: "worker", Dir: "myrig", Provider: "claude"}},
	}
	stubDoctorSessionStore(t, map[string]string{
		"session_name": "gc-worker-1",
		"template":     "myrig/worker",
		"agent_name":   "myrig/worker-1",
		"provider":     "claude",
		"work_dir":     worktree,
		"state":        "awake",
	})

	got := missingSinkCandidateNames(doctorSkillMissingSinkCandidates(city, cfg)())
	c, ok := got["gc-worker-1"]
	if !ok {
		t.Fatalf("candidates = %v, want gc-worker-1", got)
	}
	if want := filepath.Join(rigPath, ".claude", "skills"); c.ScopeSink != want {
		t.Fatalf("ScopeSink = %q, want %q", c.ScopeSink, want)
	}
	if want := filepath.Join(worktree, ".claude", "skills"); c.SessionSink != want {
		t.Fatalf("SessionSink = %q, want %q", c.SessionSink, want)
	}
}

// TestDoctorSkillMissingSinkCandidatesSkipStage2IneligibleSessions asserts
// sessions the stage-2 materialization gate excludes are not candidates:
// their work dir is never materialized into, so an empty sink there is
// expected. The dangling-sink scan still sees every live sink.
func TestDoctorSkillMissingSinkCandidatesSkipStage2IneligibleSessions(t *testing.T) {
	city := t.TempDir()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Scope: "city", Provider: "claude"},
			{Name: "acpworker", Scope: "city", Provider: "claude", Session: "acp"},
		},
	}
	stubDoctorSessionStore(t,
		map[string]string{"session_name": "gc-worker", "template": "worker", "agent_name": "worker", "provider": "claude", "work_dir": filepath.Join(t.TempDir(), "a"), "state": "awake"},
		map[string]string{"session_name": "gc-acp", "template": "acpworker", "agent_name": "acpworker", "provider": "claude", "work_dir": filepath.Join(t.TempDir(), "b"), "state": "awake"},
	)

	got := missingSinkCandidateNames(doctorSkillMissingSinkCandidates(city, cfg)())
	if _, ok := got["gc-worker"]; !ok || len(got) != 1 {
		t.Fatalf("candidates = %v, want only gc-worker", got)
	}

	cfg.Session.Provider = "subprocess"
	if got := doctorSkillMissingSinkCandidates(city, cfg)(); len(got) != 0 {
		t.Fatalf("candidates under subprocess = %v, want none (subprocess does not run PreStart)", got)
	}
	if sinks := doctorLiveSessionSinks(city, cfg)(); len(sinks) != 2 {
		t.Fatalf("dangling-sink live sinks = %v, want both sessions", sinks)
	}
}

func TestDoctorWrapperSkillVendors(t *testing.T) {
	for _, deadSink := range []string{".claude/skills", ".agents/skills"} {
		t.Run(deadSink, func(t *testing.T) {
			city, work, standalone := t.TempDir(), t.TempDir(), ""
			cfg := &config.City{
				Providers: map[string]config.ProviderSpec{"launcher": {Base: &standalone, SkillVendors: []string{"claude", "codex", "pi"}}},
				Agents:    []config.Agent{{Name: "worker", Scope: "city", Provider: "launcher"}},
			}
			stubDoctorSessionStore(t, map[string]string{"session_name": "worker-session", "template": "worker", "agent_name": "worker", "provider": "launcher", "work_dir": work, "state": "awake"})
			if got := doctorSkillStaticSinks(city, cfg); len(got) != 2 {
				t.Fatalf("static sinks = %v", got)
			}
			if got := doctorLiveSessionSinks(city, cfg)(); len(got) != 2 {
				t.Fatalf("live sinks = %v", got)
			}
			dead := filepath.Join(work, deadSink, "stale")
			if err := os.MkdirAll(filepath.Dir(dead), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), dead); err != nil {
				t.Fatal(err)
			}
			result := doctor.NewSkillDanglingSinkCheck(doctorSkillStaticSinks(city, cfg), nil, doctorLiveSessionSinks(city, cfg)).Run(nil)
			if result.Status != doctor.StatusWarning || !strings.Contains(strings.Join(result.Details, " "), dead) {
				t.Fatalf("dangling check = %+v", result)
			}
		})
	}
	t.Run("each sink assessed separately", func(t *testing.T) {
		city, work, standalone := t.TempDir(), t.TempDir(), ""
		cfg := &config.City{Providers: map[string]config.ProviderSpec{"launcher": {Base: &standalone, SkillVendors: []string{"claude", "codex"}}}, Agents: []config.Agent{{Name: "worker", Scope: "city", Provider: "launcher"}}}
		for _, sink := range []string{".claude/skills", ".agents/skills"} {
			writeSkillSource(t, filepath.Join(city, sink, "plan"))
		}
		writeSkillSource(t, filepath.Join(work, ".claude", "skills", "plan"))
		stubDoctorSessionStore(t, map[string]string{"session_name": "worker-session", "template": "worker", "provider": "launcher", "work_dir": work, "state": "awake"})
		result := doctor.NewSkillMissingSinkCheck(doctorSkillMissingSinkCandidates(city, cfg)).Run(nil)
		if result.Status != doctor.StatusWarning || len(result.Details) != 1 || !strings.Contains(result.Details[0], filepath.Join(work, ".agents", "skills")) {
			t.Fatalf("missing check = %+v", result)
		}
	})
}
