package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/validation"
)

// runStage1SkillMaterialization performs stage-1 skill materialization
// for every eligible agent in cfg. Stage 1 materializes at each
// agent's scope root (city or rig path). Session-worktree
// materialization (stage 2) is a separate PreStart-based path wired
// in by template_resolve.go via skill_integration.go.
//
// Stage-1 runs in the gc controller process on the host filesystem,
// so eligibility is "can the agent read from this host scope root?"
// — broader than the stage-2 "runtime executes host-side PreStart"
// gate. tmux and subprocess are both eligible (both read files from
// the host). k8s and acp are not (k8s pods don't share the scope
// root; acp runs in-process and doesn't read from it). Hybrid is
// per-session-routed; conservatively ineligible until v0.15.2.
//
// Catalog load happens once per scope per call and feeds every
// agent's materialization in this tick. Per-agent errors
// (LoadAgentCatalog, MaterializeAgent) are logged to stderr and do
// not abort the pass — the supervisor should continue reconciling
// every other agent. Shared-catalog load failures are also logged and
// then downgraded to an empty shared desired set, while preserving
// owned-root cleanup so stale gc-managed symlinks can still be pruned.
func runStage1SkillMaterialization(cityPath string, cfg *config.City, stderr io.Writer) error {
	if cfg == nil {
		return nil
	}
	skipPass := stage1SkillSkipLog.beginPass(cityPath)
	defer skipPass.finish()

	for _, req := range stage1SkillRequests(cityPath, cfg, stderr) {
		res, merr := materialize.Run(req.Request)
		if merr != nil {
			skipPass.markIncomplete(req.Agent)
			fmt.Fprintf(stderr, "gc: stage-1 materialize-skills for agent %q at %s: %v\n", //nolint:errcheck // best-effort stderr
				req.Agent, req.Request.SinkDir, merr)
			continue
		}
		for _, s := range res.Skipped {
			// A skip is the standing outcome for user content at a sink
			// path; report it once per episode, not on every pass
			// (skill_skip_log.go).
			msg := fmt.Sprintf("gc: agent %q skipped skill %q at %s — %s", req.Agent, s.Name, s.Path, s.Reason)
			if skipPass.shouldReport(req.Agent, s.Path, msg) {
				fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
			}
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(stderr, "gc: agent %q stage-1 materialize warning: %s\n", //nolint:errcheck // best-effort stderr
				req.Agent, w)
		}
	}
	return nil
}

// stage1SkillRequest is one agent's stage-1 skill materialization pass.
type stage1SkillRequest struct {
	Agent   string
	Request materialize.Request
}

// stage1SkillRequests builds the stage-1 skill pass of every eligible agent,
// in config order, loading each scope's shared catalog once. Catalog load
// errors are logged and degrade as runStage1SkillMaterialization documents.
// Both the real pass and the dry-run plan run exactly these requests.
func stage1SkillRequests(cityPath string, cfg *config.City, stderr io.Writer) []stage1SkillRequest {
	catalogs := make(map[string]materialize.CityCatalog)
	loadCatalog := func(rigName string) materialize.CityCatalog {
		if cat, ok := catalogs[rigName]; ok {
			return cat
		}
		result := loadSharedSkillCatalogWithFallback(cityPath, cfg, rigName)
		cat := result.Catalog
		if result.Err != nil {
			if stderr != nil {
				if rigName == "" {
					fmt.Fprintf(stderr, "gc: stage-1 materialize-skills: load shared skill catalog for city scope: %v\n", result.Err) //nolint:errcheck // best-effort stderr
				} else {
					fmt.Fprintf(stderr, "gc: stage-1 materialize-skills: load shared skill catalog for rig %q: %v\n", rigName, result.Err) //nolint:errcheck // best-effort stderr
				}
			}
			if result.Mode == sharedCatalogLoadDirect {
				cat.Entries = nil
				cat.Shadowed = nil
			}
			catalogs[rigName] = cat
			return catalogs[rigName]
		}
		catalogs[rigName] = cat
		return cat
	}

	var reqs []stage1SkillRequest
	rt := cityMaterializationRuntime(cfg, cityPath)
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if !canStage1Materialize(rt, agent) {
			continue
		}
		provider := effectiveAgentProvider(agent, cfg.Workspace.Provider)
		vendors, err := materialize.ProviderSinks(provider, cfg.Providers)
		if err != nil {
			fmt.Fprintf(stderr, "gc: stage-1 materialize-skills: %v\n", err) //nolint:errcheck // best-effort stderr
			continue
		}
		if len(vendors) == 0 {
			continue
		}

		agentCat, lerr := materialize.LoadAgentCatalog(agent.SkillsDir)
		if lerr != nil {
			fmt.Fprintf(stderr, "gc: stage-1 materialize-skills for agent %q: LoadAgentCatalog %q: %v\n", //nolint:errcheck // best-effort stderr
				agent.QualifiedName(), agent.SkillsDir, lerr)
			// Continue with empty agent catalog rather than skipping the
			// whole materialization — the shared catalog still delivers.
			agentCat = materialize.AgentCatalog{}
		}

		rigName := agentRigScopeName(agent, cfg.Rigs)
		cityCat := loadCatalog(rigName)
		desired := materialize.EffectiveSet(cityCat, agentCat)

		// Resolve the agent's scope root to an absolute path. Use the
		// un-canonicalized form here so the materializer writes into
		// the operator-intended location (e.g., /city/rigs/fe even
		// when it's a symlink to /private/city/...). canonicalisation
		// happens at comparison time inside MaterializeAgent via
		// EvalSymlinks, so owner-root matching still works.
		scopeRoot := resolveAgentScopeRoot(agent, cityPath, cfg.Rigs)
		if !filepath.IsAbs(scopeRoot) {
			scopeRoot = filepath.Join(cityPath, scopeRoot)
		}

		owned := append([]string{}, cityCat.OwnedRoots...)
		if agentCat.OwnedRoot != "" {
			owned = append(owned, agentCat.OwnedRoot)
		}
		if len(desired) == 0 && len(owned) == 0 {
			continue
		}

		for _, vendor := range vendors {
			reqs = append(reqs, stage1SkillRequest{
				Agent: agent.QualifiedName(),
				Request: materialize.Request{
					SinkDir:          filepath.Join(scopeRoot, vendor),
					Desired:          desired,
					OwnedRoots:       owned,
					LegacyNames:      materialize.LegacyStubNames(),
					LegacyOwnedRoots: materialize.LegacyOwnedRootsFor(cityPath),
				},
			})
		}
	}
	return reqs
}

// checkSkillCollisions runs the skill-collision validator before
// materialization. Two agents sharing the same (scope-root, vendor)
// sink cannot both provide an agent-local skill under the same name
// — one of them would overwrite the other's symlink with a different
// target. Returns a formatted error suitable for direct display to
// the operator; nil when there are no collisions.
//
// `gc start` uses this as a hard gate (returning an error fails
// start). The supervisor tick runs it on every reconcile and fails
// the tick's materialize step on violation, leaving previously-
// materialized skills in place.
//
// cityPath is used to rewrite the "<city>" sentinel in the formatted
// error to the operator-visible city root.
func checkSkillCollisions(cfg *config.City, cityPath string) error {
	if cfg == nil {
		return nil
	}
	if err := validation.ValidateSkillVendors(cfg); err != nil {
		return err
	}
	collisions := validation.ValidateSkillCollisions(cfg)
	if len(collisions) == 0 {
		return nil
	}
	return fmt.Errorf("%s", doctor.FormatSkillCollisions(collisions, cityPath))
}
