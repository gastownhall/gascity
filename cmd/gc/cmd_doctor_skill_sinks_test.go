package main

import (
	"path/filepath"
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
