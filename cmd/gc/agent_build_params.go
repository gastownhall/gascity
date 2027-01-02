package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/poolplan"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
)

// agentBuildParams holds shared, per-city parameters for building agents.
// These are constant across all agents in a single buildDesiredState call.
type agentBuildParams struct {
	city            *config.City
	cityName        string
	cityPath        string
	workspace       *config.Workspace
	agents          []config.Agent
	providers       map[string]config.ProviderSpec
	lookPath        config.LookPathFunc
	fs              fsys.FS
	sp              runtime.Provider
	rigs            []config.Rig
	sessionTemplate string
	beaconTime      time.Time
	// decisionTime is this build's clock for time-dependent pool decisions
	// (kill-fence grace, alias-retry backoff); see now. Legacy sets it to the
	// build's poolDecisionTime, because its beaconTime is fixed at gc start.
	decisionTime    time.Time
	packDirs        []string
	packOverlayDirs []string
	rigOverlayDirs  map[string][]string
	globalFragments []string
	appendFragments []string // V2: city-level [agents].append_fragments / [agent_defaults].append_fragments
	stderr          io.Writer

	// beadStore is the city-level bead store for session bead lookups.
	// When non-nil, session names are derived from bead IDs ("s-{beadID}")
	// instead of the legacy SessionNameFor function.
	beadStore beads.Store

	// sessionBeads caches the open session-bead snapshot for the current
	// desired-state build so per-agent resolution does not rescan the store.
	sessionBeads *sessionBeadSnapshot

	// sessionSnapshotComplete is the controller's explicit verdict that the
	// session census used by this desired-state build is complete. Fresh pool
	// materialization is unsafe without that proof: a missing holder can make an
	// occupied concrete slot look free. sessionSnapshotCompletenessKnown
	// distinguishes production's explicit verdict from focused unit fixtures;
	// legacy fixtures infer completeness from a present, error-free snapshot.
	sessionSnapshotComplete bool
	// sessionCensusStorelessRigs names the rigs whose session-census leg failed
	// and provably holds no store, and sessionCensusOnlyStorelessGaps reports
	// that those were the census's only failed legs. Only the create gates
	// read them (hasCompleteSessionSnapshotForCreate).
	sessionCensusStorelessRigs       map[string]bool
	sessionCensusOnlyStorelessGaps   bool
	sessionSnapshotCompletenessKnown bool
	// sessionOccupancyInfos is the complete cross-store open-session census
	// used only for fresh concrete-slot reservation. Production sets it from
	// collectAllOpenSessionInfos; focused fixtures fall back to sessionBeads.
	sessionOccupancyInfos []session.Info
	// sessionCensusRigStores and sessionCensusSuspendedRigPaths retain the
	// immutable topology inputs used to produce sessionOccupancyInfos. A fresh
	// pool create re-runs that complete census while holding every derived
	// session-identifier lock; the initial snapshot alone cannot exclude a
	// foreign-store holder created after planning. Successful creates still
	// write back only to sessionBeads, the primary mutable snapshot.
	sessionCensusRigStores         map[string]beads.Store
	sessionCensusSuspendedRigPaths map[string]bool

	// assignedWorkBeads is the actionable assigned-work snapshot for this
	// build. Pool new-tier materialization uses it to avoid treating sessions
	// that already own work as available generic capacity.
	assignedWorkBeads []beads.Bead

	// poolSessionCreateBudget caps ordinary fresh pool session bead
	// materialization in a single desired-state build. Existing session beads
	// may still be reused, and dependency-floor prerequisites are exempt.
	poolSessionCreateBudget *poolplan.CreateBudget

	// retiredPoolSeats holds, by session bead ID, the pool seats legacy
	// realization retired this build to free a slot of a full pool
	// (poolSeatsElsewhere.freeSlot): the session overlay leaves them out of
	// the desired set. DesiredStateResult.RetiredPoolSeats carries them to the
	// refresh, whose build params set it from there.
	retiredPoolSeats map[string]bool

	// poolScaleCheckPartialTemplates holds pool templates whose scale_check
	// returned a partial result this build cycle. selectOrPlanPoolSessionBead
	// refuses new creates for these templates; existing-session reuse is
	// unaffected. This field is assigned in buildDesiredState after
	// evaluatePendingPoolsMap runs; newAgentBuildParams does not set it.
	poolScaleCheckPartialTemplates map[string]bool

	// providerHealthSnapshot is the per-build provider-health registry view.
	// Loaded once at the start of buildDesiredState via loadProviderHealthSnapshot,
	// which always returns a non-nil snapshot. When the registry file is absent,
	// unreadable, or empty the snapshot has present=false and check() fails-open
	// (healthy=true, registryPresent=false). This field is assigned in
	// buildDesiredState before the pool realization loop; newAgentBuildParams
	// does not set it.
	providerHealthSnapshot *providerHealthSnapshot

	// planOnly makes the pool planner decide without effects: selection skips
	// singleton identity normalization, trigger metadata skips worktree.Verify
	// (the create plan carries the spec), and the dependency floor returns a
	// create plan.
	// The effect paths (template resolution, overlay staging, hook install,
	// session-bead creates and trigger binds) refuse with errPlanOnlyEffect.
	// The v2 allocator sets it; legacy builds never do.
	planOnly bool

	// readOnly makes resolveTemplate a pure read for the v2 allocator's
	// named create (AM-N3): the work dir is resolved without mkdir, Claude
	// settings are validated and pointed at, never projected, and skill
	// snapshots are not written. Start and adopt resolve side-effecting.
	// A read-only desired-state build (gc start --dry-run) also skips
	// overlay staging and hook installation (resolveTemplatePrepared,
	// installAgentSideEffects).
	readOnly bool

	// gitLatch records that a default-branch probe missed its deadline, so
	// the build's remaining probes are skipped. It is a pointer because build
	// params are copied by value and every copy must share one latch.
	// newAgentBuildParams sets it; params built as literals leave it nil,
	// which never latches.
	gitLatch *gitProbeLatch

	// gitProbeDeadline bounds one default-branch probe. Zero means
	// defaultGitProbeTimeout; tests set it small.
	gitProbeDeadline time.Duration

	// realizeProbe times and counts pool realization for the realize_pools
	// trace record. Set by buildDesiredState around its realization loop only;
	// nil elsewhere, which disables the counters.
	realizeProbe *poolRealizeProbe

	// realizeMemo is the v2 allocator's per-pass realization index for one
	// pool agent (allocator_index.go). Legacy never sets it: nil is legacy's
	// path, unchanged.
	realizeMemo *poolRealizeMemo

	// beadNames caches qualifiedName → session_name mappings resolved
	// during this build cycle. Populated lazily by resolveSessionName.
	beadNames map[string]string

	// skillCatalog is the shared skill catalog for this city (union of
	// city pack's skills/ and every bootstrap implicit-import pack's
	// skills/). Loaded once per build cycle and reused across every
	// agent. Nil when LoadCityCatalog returned an error — the build
	// continues without skill materialization participation in
	// fingerprints or PreStart injection. The load error is logged to
	// stderr at params-construction time.
	skillCatalog *materialize.CityCatalog
	// skillCatalogFromCache reports whether skillCatalog came from the
	// last-good cache rather than the current LoadCityCatalog result.
	skillCatalogFromCache bool
	// skillCatalogFailed reports a city catalog load that failed with no
	// cached catalog to fall back on: skills contribute nothing this cycle.
	skillCatalogFailed bool
	// rigSkillCatalogs caches rig-specific shared catalogs. Each entry
	// includes city-shared skills plus any rig-import shared catalogs.
	rigSkillCatalogs map[string]*materialize.CityCatalog
	// rigSkillCatalogsFromCache reports which rig entries came from the
	// last-good cache rather than the current LoadCityCatalog result.
	rigSkillCatalogsFromCache map[string]bool
	// failedRigSkillCatalogs tracks rig scopes whose shared catalog
	// failed to load for this build. Agents in those rigs must not
	// fall back to the city catalog or they will inject stage-2 skill
	// hooks that reload the broken rig catalog and fail at runtime.
	failedRigSkillCatalogs map[string]bool

	// sessionProvider is cfg.Session.Provider (the city-level session
	// runtime selector: "" / "tmux" / "subprocess" / "acp" / "k8s" /
	// etc.). Used by the skill materialization integration to decide
	// stage-2 eligibility.
	sessionProvider string

	// providerUnresolved collects the provider-not-in-PATH failures that
	// dropped templates from this build, so buildDesiredState can report
	// the hole instead of just returning a smaller desired set. A pointer,
	// not a slice: resolveTemplateForSessionBeadInfo (and any other seam
	// that scopes params via `local := *bp`) must accumulate into the same
	// place as the parent. Nil in focused unit fixtures that
	// build params by hand; every recording site is nil-receiver-safe.
	providerUnresolved *providerUnresolvedSet
}

// hasCompleteSessionSnapshot reports whether a store-backed build has a
// complete session census. Storeless legacy builds do not allocate persistent
// session rows and therefore do not require the bead snapshot. The inference
// lane keeps focused unit fixtures concise; production always sets the explicit
// verdict after both the primary snapshot load and the cross-store census.
// hasCompleteSessionSnapshotForCreate is the create gate's form of
// hasCompleteSessionSnapshot. A census whose only failed legs are rig legs
// that provably hold no store (storelessRigCensusGaps) is complete for every
// template outside those rigs: such a leg holds no session row, so it can
// reserve no identifier. A template bound to one of those rigs still holds.
// Every other consumer keeps reading the snapshot as partial.
func (p *agentBuildParams) hasCompleteSessionSnapshotForCreate(cfgAgent *config.Agent) bool {
	if p.hasCompleteSessionSnapshot() {
		return true
	}
	if p == nil || p.beadStore == nil || len(p.sessionCensusStorelessRigs) == 0 || !p.sessionCensusOnlyStorelessGaps {
		return false
	}
	if p.sessionBeads == nil || p.sessionBeads.LoadError() != nil {
		return false
	}
	return !agentBoundToAnyRig(cfgAgent, p.sessionCensusStorelessRigs)
}

func (p *agentBuildParams) hasCompleteSessionSnapshot() bool {
	if p == nil {
		return false
	}
	if p.beadStore == nil {
		return true
	}
	if p.sessionSnapshotCompletenessKnown {
		return p.sessionSnapshotComplete
	}
	return p.sessionBeads != nil && p.sessionBeads.LoadError() == nil
}

// recordProviderUnresolved forwards one template-resolution error to this
// build's provider-not-in-PATH accumulator, and reports whether the error was
// one. Nil-safe on both the params and the accumulator so the legacy fixtures
// that hand-build params (and the storeless paths that pass a nil bp) stay
// working.
func (p *agentBuildParams) recordProviderUnresolved(template string, err error) bool {
	if p == nil {
		return false
	}
	return p.providerUnresolved.record(template, err)
}

// now is the build's decision clock: decisionTime when the caller set it,
// else beaconTime, which the v2 allocator sets to its pass time. The pool
// decide reads no wall clock (allocator_decide_purity_test.go).
func (p *agentBuildParams) now() time.Time {
	if p == nil {
		return time.Time{}
	}
	if !p.decisionTime.IsZero() {
		return p.decisionTime
	}
	return p.beaconTime
}

// newAgentBuildParams constructs agentBuildParams from the common startup values.
func newAgentBuildParams(cityName, cityPath string, cfg *config.City, sp runtime.Provider, beaconTime time.Time, store beads.Store, stderr io.Writer) *agentBuildParams {
	params := baseAgentBuildParams(cityName, cityPath, cfg, sp, beaconTime, store, stderr)
	params.gitLatch = &gitProbeLatch{}
	if store != nil {
		params.poolSessionCreateBudget = poolplan.NewCreateBudget(cfg.Daemon.MaxWakesPerTickOrDefault())
	}
	// Load the shared skill catalog once per build cycle. Transient load
	// failures (filesystem race during dolt sync / heavy I/O) used to
	// silently set skillCatalog = nil for that tick, which dropped every
	// `skills:*` entry from FingerprintExtra and flipped CoreFingerprint
	// for every live session → config-drift drain storm. Fall back to the
	// last successfully cached catalog for this exact input set so the
	// fingerprint stays stable across transient failures. A truly empty
	// catalog still propagates; bootstrap-backed empty successes get one
	// grace tick before the empty result replaces the cache so stale skill
	// sources do not stick around forever.
	cityCatalog := loadSharedSkillCatalogWithFallback(cityPath, cfg, "")
	if cityCatalog.Err != nil {
		if cityCatalog.Mode == sharedCatalogLoadCachedOnError {
			catCopy := cityCatalog.Catalog
			params.skillCatalog = &catCopy
			params.skillCatalogFromCache = true
			if stderr != nil {
				fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog %v (using cached catalog to avoid drift)\n", cityCatalog.Err) //nolint:errcheck // best-effort stderr
			}
		} else {
			params.skillCatalogFailed = true
			if stderr != nil {
				fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog %v (no cached catalog; skills will not contribute to fingerprints this tick)\n", cityCatalog.Err) //nolint:errcheck // best-effort stderr
			}
		}
	} else {
		catCopy := cityCatalog.Catalog
		params.skillCatalog = &catCopy
		if cityCatalog.Mode == sharedCatalogLoadCachedOnEmptyGrace {
			params.skillCatalogFromCache = true
			if stderr != nil {
				fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog returned empty while bootstrap skills were unavailable (using cached catalog to avoid drift)\n") //nolint:errcheck // best-effort stderr
			}
		}
	}
	for rigName := range cfg.RigPackSkills {
		rigCatalog := loadSharedSkillCatalogWithFallback(cityPath, cfg, rigName)
		if rigCatalog.Err != nil {
			if rigCatalog.Mode == sharedCatalogLoadCachedOnError {
				if params.rigSkillCatalogs == nil {
					params.rigSkillCatalogs = make(map[string]*materialize.CityCatalog)
				}
				if params.rigSkillCatalogsFromCache == nil {
					params.rigSkillCatalogsFromCache = make(map[string]bool)
				}
				catCopy := rigCatalog.Catalog
				params.rigSkillCatalogs[rigName] = &catCopy
				params.rigSkillCatalogsFromCache[rigName] = true
				if stderr != nil {
					fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog rig %q %v (using cached catalog to avoid drift)\n", rigName, rigCatalog.Err) //nolint:errcheck // best-effort stderr
				}
				continue
			}
			if params.failedRigSkillCatalogs == nil {
				params.failedRigSkillCatalogs = make(map[string]bool)
			}
			params.failedRigSkillCatalogs[rigName] = true
			if stderr != nil {
				fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog rig %q %v (no cached catalog; skills will not contribute to fingerprints this tick)\n", rigName, rigCatalog.Err) //nolint:errcheck // best-effort stderr
			}
			continue
		}
		if params.rigSkillCatalogs == nil {
			params.rigSkillCatalogs = make(map[string]*materialize.CityCatalog)
		}
		catCopy := rigCatalog.Catalog
		params.rigSkillCatalogs[rigName] = &catCopy
		if rigCatalog.Mode == sharedCatalogLoadCachedOnEmptyGrace {
			if params.rigSkillCatalogsFromCache == nil {
				params.rigSkillCatalogsFromCache = make(map[string]bool)
			}
			params.rigSkillCatalogsFromCache[rigName] = true
			if stderr != nil {
				fmt.Fprintf(stderr, "buildDesiredState: LoadCityCatalog rig %q returned empty while bootstrap skills were unavailable (using cached catalog to avoid drift)\n", rigName) //nolint:errcheck // best-effort stderr
			}
		}
	}
	return params
}

// baseAgentBuildParams is agentBuildParams from config alone: no skill
// catalogs and no create budget.
func baseAgentBuildParams(cityName, cityPath string, cfg *config.City, sp runtime.Provider, beaconTime time.Time, store beads.Store, stderr io.Writer) *agentBuildParams {
	return &agentBuildParams{
		city:            cfg,
		cityName:        cityName,
		cityPath:        cityPath,
		workspace:       &cfg.Workspace,
		agents:          append([]config.Agent(nil), cfg.Agents...),
		providers:       cfg.Providers,
		lookPath:        exec.LookPath,
		fs:              fsys.OSFS{},
		sp:              sp,
		rigs:            cfg.Rigs,
		sessionTemplate: cfg.Workspace.SessionTemplate,
		beaconTime:      beaconTime,
		packDirs:        cfg.PackDirs,
		packOverlayDirs: cfg.PackOverlayDirs,
		rigOverlayDirs:  cfg.RigOverlayDirs,
		globalFragments: cfg.Workspace.GlobalFragments,
		appendFragments: mergeFragmentLists(cfg.AgentDefaults.AppendFragments, cfg.AgentsDefaults.AppendFragments),
		beadStore:       store,
		beadNames:       make(map[string]string),
		stderr:          stderr,
		sessionProvider: cfg.Session.Provider,

		providerUnresolved: newProviderUnresolvedSet(),
	}
}

// newReadOnlyAgentBuildParams is the build params of a read-only template
// resolution (readOnly): no store, so no session-name lookup or repair, and
// no skill catalogs, which feed fingerprints and the prompt, never create
// metadata. lookPath nil keeps exec.LookPath.
func newReadOnlyAgentBuildParams(cityName, cityPath string, cfg *config.City, lookPath config.LookPathFunc, beaconTime time.Time, stderr io.Writer) *agentBuildParams {
	p := baseAgentBuildParams(cityName, cityPath, cfg, nil, beaconTime, nil, stderr)
	p.readOnly = true
	if lookPath != nil {
		p.lookPath = lookPath
	}
	return p
}

func (p *agentBuildParams) sharedSkillCatalogForAgent(agent *config.Agent) *materialize.CityCatalog {
	return p.sharedSkillCatalogSnapshotForAgent(agent)
}

func (p *agentBuildParams) sharedSkillCatalogSnapshotForAgent(agent *config.Agent) *materialize.CityCatalog {
	if p == nil || agent == nil {
		return nil
	}
	rigName := agentRigScopeName(agent, p.rigs)
	if rigName != "" && p.failedRigSkillCatalogs != nil && p.failedRigSkillCatalogs[rigName] {
		return nil
	}
	if p.rigSkillCatalogs != nil && rigName != "" {
		if cat := p.rigSkillCatalogs[rigName]; cat != nil {
			return cat
		}
	}
	return p.skillCatalog
}

// effectiveOverlayDirs merges city-level and rig-level pack overlay dirs.
// City dirs come first (lower priority), then rig-specific dirs.
func effectiveOverlayDirs(cityDirs []string, rigDirs map[string][]string, rigName string) []string {
	rigSpecific := rigDirs[rigName]
	if len(rigSpecific) == 0 {
		return cityDirs
	}
	if len(cityDirs) == 0 {
		return rigSpecific
	}
	merged := make([]string, 0, len(cityDirs)+len(rigSpecific))
	merged = append(merged, cityDirs...)
	merged = append(merged, rigSpecific...)
	return merged
}

// templateNameFor returns the configuration template name for an agent.
// For pool instances, this is the original template name (PoolName).
// For named_session expansions, the template name is cfgAgent's own
// qualified name (e.g. "pringle/crew") — qualifiedName is the session
// identity (e.g. "pringle/utz") and resolveAgentIdentity can't map it
// back to the template, so `gc internal materialize-skills` exits 1.
// For regular agents, qualifiedName already equals the template name.
func templateNameFor(cfgAgent *config.Agent, qualifiedName string) string {
	if t := agentutil.RoutedToIdentity(cfgAgent); t != "" && t != qualifiedName {
		return t
	}
	return qualifiedName
}

// resolveTmuxAliasForAgent expands the agent's tmux_alias template using the
// build params' city/rig context. Returns "" when the agent is nil or the
// template is empty. Template errors fail closed so pool reconciliation does
// not silently spawn sessions under unintended fallback names.
func (p *agentBuildParams) resolveTmuxAliasForAgent(agent *config.Agent) (string, error) {
	if p == nil {
		return "", nil
	}
	return resolveTmuxAliasForAgentIn(p.cityPath, p.cityName, p.rigs, agent)
}

// resolveTmuxAliasForAgentIn is resolveTmuxAliasForAgent for callers without
// build params, such as the v2 allocator's create effect.
func resolveTmuxAliasForAgentIn(cityPath, cityName string, rigs []config.Rig, agent *config.Agent) (string, error) {
	if agent == nil {
		return "", nil
	}
	resolved, err := workdirutil.ResolveTmuxAlias(cityPath, cityName, *agent, rigs)
	if err != nil {
		return "", fmt.Errorf("resolving tmux_alias for %q: %w", agent.QualifiedName(), err)
	}
	return resolved, nil
}

// defaultGitProbeTimeout bounds one default-branch probe on the build path.
const defaultGitProbeTimeout = 10 * time.Second

// gitProbeLatch records that a default-branch probe did not complete within
// its deadline. The zero value is ready to use; a nil latch never trips.
type gitProbeLatch struct {
	mu  sync.Mutex
	err error
}

// tripped reports whether a probe has failed to complete.
func (l *gitProbeLatch) tripped() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err != nil
}

// trip records err and reports whether this call was the first to do so.
func (l *gitProbeLatch) trip(err error) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	first := l.err == nil
	if first {
		l.err = err
	}
	return first
}

// gitProbeTimeout returns the deadline for one default-branch probe.
func (p *agentBuildParams) gitProbeTimeout() time.Duration {
	if p == nil || p.gitProbeDeadline <= 0 {
		return defaultGitProbeTimeout
	}
	return p.gitProbeDeadline
}

// defaultBranch returns the default branch a prompt renders for an agent in
// dir: the rig's recorded value when set, "main" for an unset dir, otherwise a
// git probe bounded by gitProbeTimeout. A probe that does not complete
// returns "" (never a guessed "main") and latches the build, so one wedged
// repository costs one deadline per build rather than one per agent.
func (p *agentBuildParams) defaultBranch(rigName, dir string) string {
	if branch := recordedDefaultBranch(rigName, p.rigs); branch != "" {
		return branch
	}
	if dir == "" {
		return "main"
	}
	if p.gitLatch.tripped() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.gitProbeTimeout())
	defer cancel()
	branch, err := git.New(dir).DefaultBranchCtx(ctx)
	if err != nil {
		if p.gitLatch.trip(err) && p.stderr != nil {
			fmt.Fprintf(p.stderr, "buildDesiredState: default-branch probe in %s did not complete (deadline %s) (%v); the build's remaining probes are skipped and DefaultBranch renders empty\n", dir, p.gitProbeTimeout(), err) //nolint:errcheck // best-effort stderr
		}
		return ""
	}
	return branch
}
