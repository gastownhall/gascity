package main

import (
	"path/filepath"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/materialize"
)

// doctorSkillStaticSinks resolves the config-derived skill sink
// directories the dangling-sink doctor check scans: every agent's
// scope-root × provider vendor sink, mirroring the stage-1
// materializer's targeting (skill_supervisor.go) so the check sees
// exactly the directories the materializer writes.
func doctorSkillStaticSinks(cityPath string, cfg *config.City) []string {
	var sinks []string
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		provider := effectiveAgentProvider(agent, cfg.Workspace.Provider)
		vendors, err := materialize.ProviderSinks(provider, cfg.Providers)
		if err != nil {
			continue
		}
		scopeRoot := resolveAgentScopeRoot(agent, cityPath, cfg.Rigs)
		if !filepath.IsAbs(scopeRoot) {
			scopeRoot = filepath.Join(cityPath, scopeRoot)
		}
		for _, vendor := range vendors {
			sinks = append(sinks, filepath.Join(scopeRoot, vendor))
		}
	}
	return sinks
}

// doctorLiveSessionSinks returns a lazy enumerator for the dangling-sink
// doctor check: each live (non-closed) session's WorkDir × vendor sink.
// Stage-2 sessions materialize into their per-session worktree, not the
// scope root, so scope-root-only scanning misses exactly the crew sinks
// hq-38je found broken. Laziness keeps the session store out of doctor
// check construction; a store failure yields no live sinks rather than
// failing the whole check (the static sinks still scan).
func doctorLiveSessionSinks(cityPath string, cfg *config.City) func() []string {
	return func() []string {
		var sinks []string
		for _, c := range doctorLiveSessionSinkCandidates(cityPath, cfg)() {
			sinks = append(sinks, c.SessionSink)
		}
		return sinks
	}
}

// doctorLiveSessionSinkCandidate pairs one live session's own skill sink
// with the scope-root sink of the agent it was started from, so the
// missing-sink check can tell "this agent has no skills to deliver" apart
// from "this session's cwd cannot see the skills its agent has".
type doctorLiveSessionSinkCandidate struct {
	SessionName string
	SessionSink string        // WorkDir × vendor sink for this session
	ScopeSink   string        // the originating agent's scope-root × vendor sink
	Agent       *config.Agent // the configured agent the session runs, nil when unconfigured
}

// doctorLiveSessionSinkCandidates is the shared lazy session-store scan
// behind doctorLiveSessionSinks (dangling links) and the missing-sink
// check registered alongside it: both need the live WorkDir × vendor sink,
// and the latter additionally needs the originating agent's scope-root
// sink to know whether skills exist to have been materialized at all.
func doctorLiveSessionSinkCandidates(cityPath string, cfg *config.City) func() []doctorLiveSessionSinkCandidate {
	return func() []doctorLiveSessionSinkCandidate {
		infos, err := doctorLiveSessionInfos(cityPath, cfg)
		if err != nil {
			return nil
		}
		var out []doctorLiveSessionSinkCandidate
		for _, info := range infos {
			if info.WorkDir == "" {
				continue
			}
			vendors, err := materialize.ProviderSinks(info.Provider, cfg.Providers)
			if err != nil {
				continue
			}
			agent := findSessionAgentByTemplate(cfg, resolvedSessionTemplateInfo(info, cfg))
			// Every live session sink is kept here, including where the
			// scope sink equals the session sink (the common case): the
			// sibling dangling-sink check (doctorLiveSessionSinks) needs
			// every live sink scanned regardless of scope-root equality.
			// The missing-sink check cannot flag that case, since a
			// directory is never "missing" relative to itself.
			for _, vendor := range vendors {
				out = append(out, doctorLiveSessionSinkCandidate{
					SessionName: info.SessionName,
					SessionSink: filepath.Join(info.WorkDir, vendor),
					ScopeSink:   doctorAgentScopeSink(cityPath, cfg, agent, vendor),
					Agent:       agent,
				})
			}
		}
		return out
	}
}

// doctorSkillMissingSinkCandidates adapts doctorLiveSessionSinkCandidates
// to the doctor package's public candidate type for the missing-sink check.
// Only sessions whose runtime passes the stage-2 materialization gate are
// candidates: a session the gate excludes (an ACP agent, or a runtime that
// does not run PreStart on the host filesystem) is never materialized into
// its work dir, so an empty sink there is expected, not a gap.
func doctorSkillMissingSinkCandidates(cityPath string, cfg *config.City) func() []doctor.SkillMissingSinkCandidate {
	fn := doctorLiveSessionSinkCandidates(cityPath, cfg)
	return func() []doctor.SkillMissingSinkCandidate {
		rt := cityMaterializationRuntime(cfg, cityPath)
		var out []doctor.SkillMissingSinkCandidate
		for _, c := range fn() {
			if !isStage2EligibleSession(rt, c.Agent) {
				continue
			}
			out = append(out, doctor.SkillMissingSinkCandidate{
				SessionName: c.SessionName,
				SessionSink: c.SessionSink,
				ScopeSink:   c.ScopeSink,
			})
		}
		return out
	}
}

// doctorAgentScopeSink resolves agent's scope-root × vendor sink path, or
// "" when the session runs no configured agent.
func doctorAgentScopeSink(cityPath string, cfg *config.City, agent *config.Agent, vendor string) string {
	if agent == nil {
		return ""
	}
	scopeRoot := resolveAgentScopeRoot(agent, cityPath, cfg.Rigs)
	if !filepath.IsAbs(scopeRoot) {
		scopeRoot = filepath.Join(cityPath, scopeRoot)
	}
	return filepath.Join(scopeRoot, vendor)
}
