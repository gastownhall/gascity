package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

func workerSessionCatalogWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City) (*worker.SessionCatalog, error) {
	if onWorkerSite(cityPath) {
		// The box's guard runs nothing, so its IsRunning is not the remote
		// runtime's liveness: the catalog reports the persisted state.
		sp = nil
	}
	factory, err := workerFactoryWithConfig(cityPath, store, sp, cfg)
	if err != nil {
		return nil, err
	}
	return factory.Catalog()
}

func workerFactoryWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City) (*worker.Factory, error) {
	return workerFactoryWithStaleKeyDetectionWaiter(cityPath, store, sp, cfg, nil)
}

// workerFactoryWithStaleKeyDetectionWaiter builds a factory whose usage
// attribution reads work beads from store only: city-resident beads. A caller
// that serves rig-resident work uses workerFactoryWithAttribution.
func workerFactoryWithStaleKeyDetectionWaiter(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	waiter session.StaleKeyDetectionWaiter,
) (*worker.Factory, error) {
	return workerFactoryWithAttribution(cityPath, store, sp, cfg, waiter, nil, nil)
}

// workerFactoryWithAttribution is the factory constructor with formula
// attribution injected: resolveBead reads a work bead wherever it lives (nil
// falls back to store) and memo outlives the factory (nil derives every time).
func workerFactoryWithAttribution(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	waiter session.StaleKeyDetectionWaiter,
	resolveBead func(id string) (beads.Bead, error),
	memo *worker.FormulaNameMemo,
) (*worker.Factory, error) {
	var (
		resolveTransport func(template, provider string) string
		searchPaths      []string
	)
	if cfg != nil {
		rigContext := currentRigContext(cfg)
		resolveTransport = func(template, provider string) string {
			agentCfg, ok := resolveAgentIdentity(cfg, template, rigContext)
			if ok {
				resolved, err := config.ResolveProvider(
					&agentCfg,
					&cfg.Workspace,
					cfg.Providers,
					func(name string) (string, error) { return name, nil },
				)
				if err != nil {
					return agentCfg.Session
				}
				return config.ResolveSessionCreateTransport(agentCfg.Session, resolved)
			}
			provider = strings.TrimSpace(provider)
			if provider == "" {
				provider = strings.TrimSpace(template)
			}
			if provider == "" {
				return ""
			}
			resolved, err := config.ResolveProvider(
				&config.Agent{Provider: provider},
				&cfg.Workspace,
				cfg.Providers,
				func(name string) (string, error) { return name, nil },
			)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(resolved.ProviderSessionCreateTransport())
		}
		searchPaths = worker.MergeSearchPaths(cfg.Daemon.ObservePaths)
	}
	return worker.NewFactory(worker.FactoryConfig{
		Store:                   store,
		Provider:                sp,
		CityPath:                cityPath,
		CityConfig:              cfg,
		SearchPaths:             searchPaths,
		Recorder:                cliFactoryEventsRecorder(cityPath, cfg),
		UsageSink:               usageSinkForCity(cfg, cityPath),
		ResolveTransport:        resolveTransport,
		ResolveSessionRuntime:   workerSessionRuntimeResolverWithConfig(cityPath, cfg),
		StaleKeyDetectionWaiter: waiter,
		Pricing:                 cfg.PricingRegistry(),
		RuntimeLeaseTTL:         session.RuntimeLeaseTTLFor(cfg),
		ResolveBead:             resolveBead,
		FormulaMemo:             memo,
		// The zero store resolves no class store: a deferred submit writes
		// no shadow, so it opens nothing.
		DeferredSubmits: openNudgeQueue(cityPath, beads.NudgesStore{}).Queue,
	})
}

func workerSessionRuntimeResolverWithConfig(cityPath string, cfg *config.City) worker.SessionRuntimeResolver {
	if cfg == nil {
		return nil
	}
	return func(info session.Info, sessionKind string, metadata map[string]string) (*worker.ResolvedRuntime, error) {
		runtimeCfg, err := resolvedWorkerRuntimeWithConfigAndMetadata(cityPath, cfg, info, sessionKind, metadata)
		if err != nil {
			return nil, err
		}
		if runtimeCfg == nil {
			return nil, nil
		}
		normalized, err := worker.NormalizeResolvedRuntime(*runtimeCfg)
		if err != nil {
			return nil, err
		}
		return &normalized, nil
	}
}

func workerSessionCreateHints(resolved *config.ResolvedProvider) runtime.Config {
	if resolved == nil {
		return runtime.Config{}
	}
	hints := agent.StartupHints{
		Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
		ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
		ReadyDelayMs:           resolved.ReadyDelayMs,
		NotReadyMarkers:        resolved.NotReadyMarkers,
		ProcessNames:           resolved.ProcessNames,
		EmitsPermissionWarning: resolved.EmitsPermissionWarning,
		AcceptStartupDialogs:   resolved.AcceptStartupDialogs,
		// ga-c4w: the unmanaged `gc session new` direct-start path (controller
		// down) builds its runtime hints here. Default interactive CLI creates to
		// mouse-on so the tmux wheel drives copy-mode scrollback. Pool/headless
		// agents never reach this function — they resolve MouseOn via the
		// reconciler's templateParamsToConfig (cfgAgent.MouseModeOn()=false), so
		// this does not weaken controller-poll safety.
		MouseOn: true,
	}
	// Project through the single StartupHints → runtime.Config mapping so this
	// CLI create path can never silently drop a hint field the reconciler
	// threads (gc-0tna7). It still populates only the provider-resolvable subset
	// above; closing the remaining create-vs-resume population gap is the
	// internal/worker.Factory follow-up.
	return hints.ToRuntimeConfig()
}

// applyWorkerOverlayHints populates the provider-overlay staging fields
// (ProviderName/ProviderOverlayName/InstallAgentHooks/PackOverlayDirs) on a
// worker create/resume runtime.Config, mirroring the canonical create-time
// sourcing in cmd/gc/template_resolve.go (resolveTemplate). The worker.Factory
// create and resume paths build runtime.Config directly and never route through
// resolveTemplate, so without this they leave these fields empty:
// OverlayProviderNames then falls back to ProviderName="" and the per-provider
// overlay (e.g. core/overlay/per-provider/pi/.pi/extensions/gc-hooks.js for a
// custom base="builtin:pi" provider) is never staged, the harness never signals
// ready, and the controller churns into a fall-back-to-claude loop (gc-6bw8o).
// Best-effort: a missing cfg/resolved (CLI direct-start fallback) leaves the
// config untouched rather than failing the start.
func applyWorkerOverlayHints(hints *runtime.Config, cfg *config.City, cityPath, template string, resolved *config.ResolvedProvider) {
	if hints == nil || cfg == nil || resolved == nil {
		return
	}
	// ProviderName is the launch family (BuiltinAncestor, e.g. "pi" for a
	// base="builtin:pi" provider); ProviderOverlayName is the concrete provider
	// name — identical to resolveTemplate's hint assignment.
	hints.ProviderName = resolvedProviderLaunchFamily(resolved)
	hints.ProviderOverlayName = strings.TrimSpace(resolved.Name)
	agentCfg := findSessionAgentByTemplate(cfg, template)
	if agentCfg == nil {
		// No agent config to resolve install-hooks/rig overlay scope against
		// (e.g. a synthetic session). Still stage city pack overlays.
		hints.PackOverlayDirs = effectiveOverlayDirs(cfg.PackOverlayDirs, cfg.RigOverlayDirs, "")
		return
	}
	hints.InstallAgentHooks = config.ResolveInstallHooks(agentCfg, &cfg.Workspace)
	rigName := sessionSetupContextForAgent(cityPath, cfg.EffectiveCityName(), firstNonEmptyGCString(agentCfg.QualifiedName(), template), agentCfg, cfg.Rigs).Rig
	hints.PackOverlayDirs = effectiveOverlayDirs(cfg.PackOverlayDirs, cfg.RigOverlayDirs, rigName)
}

func resolvedRuntimeMCPServersWithConfig(
	cityPath string,
	cfg *config.City,
	alias, template, provider, workDir string,
	transport string,
	metadata map[string]string,
) ([]runtime.MCPServerConfig, error) {
	if cfg == nil || strings.TrimSpace(workDir) == "" || strings.TrimSpace(transport) != "acp" {
		return nil, nil
	}
	identity := strings.TrimSpace(metadata[session.MCPIdentityMetadataKey])
	if identity == "" {
		identity = strings.TrimSpace(metadata["agent_name"])
	}
	if identity == "" {
		identity = strings.TrimSpace(alias)
	}
	if identity == "" {
		identity = strings.TrimSpace(template)
	}
	if identity == "" {
		identity = strings.TrimSpace(provider)
	}
	if agentCfg := findSessionAgentByTemplate(cfg, template); agentCfg != nil {
		catalog, err := materialize.EffectiveMCPForSession(cfg, cityPath, agentCfg, identity, workDir, config.QueryTopology{})
		if err != nil {
			return nil, fmt.Errorf("loading effective MCP: %w", err)
		}
		return materialize.RuntimeMCPServers(catalog.Servers), nil
	}
	synthetic := &config.Agent{Provider: provider}
	catalog, err := materialize.EffectiveMCPForSession(cfg, cityPath, synthetic, identity, workDir, config.QueryTopology{})
	if err != nil {
		return nil, fmt.Errorf("loading effective MCP: %w", err)
	}
	return materialize.RuntimeMCPServers(catalog.Servers), nil
}

func resumeRuntimeMCPServersWithConfig(
	cityPath string,
	cfg *config.City,
	info session.Info,
	resolved *config.ResolvedProvider,
	transport string,
	metadata map[string]string,
) ([]runtime.MCPServerConfig, error) {
	if cfg == nil || resolved == nil {
		return nil, nil
	}
	workDir := strings.TrimSpace(info.WorkDir)
	if workDir == "" {
		workDir = cityPath
	}
	resumeMeta := make(map[string]string)
	for key, value := range metadata {
		resumeMeta[key] = value
	}
	if agentName := strings.TrimSpace(info.AgentName); agentName != "" {
		resumeMeta["agent_name"] = agentName
	}
	mcpServers, err := resolvedRuntimeMCPServersWithConfig(
		cityPath,
		cfg,
		info.Alias,
		info.Template,
		firstNonEmptyGCString(info.Provider, resolved.Name, info.Template),
		workDir,
		transport,
		resumeMeta,
	)
	if err == nil {
		return mcpServers, nil
	}
	runtimeSnapshot, loadErr := session.LoadRuntimeMCPServersSnapshot(cityPath, info.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	if len(runtimeSnapshot) > 0 {
		return runtimeSnapshot, nil
	}
	stored, decodeErr := session.DecodeMCPServersSnapshot(resumeMeta[session.MCPServersSnapshotMetadataKey])
	if decodeErr != nil {
		return nil, fmt.Errorf("decoding stored MCP snapshot: %w", decodeErr)
	}
	return session.SanitizeStoredMCPSnapshotForResume(stored), nil
}

func newWorkerSessionHandleForResolvedRuntimeWithConfig(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	alias, explicitName, template, title, command, provider, workDir, transport string,
	resolved *config.ResolvedProvider,
	metadata map[string]string,
) (worker.Handle, error) {
	factory, err := workerFactoryWithConfig(cityPath, store, sp, cfg)
	if err != nil {
		return nil, err
	}
	mcpServers, err := resolvedRuntimeMCPServersWithConfig(cityPath, cfg, alias, template, provider, workDir, transport, metadata)
	if err != nil {
		return nil, err
	}
	sessionCfg, err := resolvedWorkerSessionConfigWithConfig(
		cityPath,
		command,
		provider,
		workDir,
		alias,
		explicitName,
		template,
		title,
		transport,
		resolved,
		metadata,
		mcpServers,
	)
	if err != nil {
		return nil, err
	}
	if err := applyWorkerCreateRuntimeInputs(&sessionCfg, cfg, cityPath, template, alias, transport, resolved); err != nil {
		return nil, err
	}
	return factory.SessionForResolvedRuntime(sessionCfg)
}

// applyWorkerCreateRuntimeInputs layers the city-config-derived inputs onto a
// direct CLI create's runtime: the session environment, the provider-overlay
// staging hints, and the program-status capture arm. Direct creates build
// runtime.Config here rather than through resolveTemplate.
func applyWorkerCreateRuntimeInputs(sessionCfg *worker.ResolvedSessionConfig, cfg *config.City, cityPath, template, alias, transport string, resolved *config.ResolvedProvider) error {
	// Project the workspace environment here before handing the runtime to the
	// worker factory. In particular, workspace.env BD_BIN must follow the same
	// schema-compatible executable as the controller and resumed sessions.
	sessionEnv, err := resolvedWorkerSessionEnvWithConfig(cityPath, cfg, resolved, template, alias, transport)
	if err != nil {
		return err
	}
	sessionCfg.Runtime.SessionEnv = sessionEnv
	sessionCfg.Runtime.Hints.Env = sessionEnv
	sessionCfg.Runtime.Hints.OperatorEnv = workerOperatorEnv(cfg, resolved, template)
	sessionCfg.Runtime.Hints.ProgramStatus, _ = config.ProgramStatusLaunchFor(cfg, resolved, transport)
	// Stage provider-overlay hooks on the CLI create path the same way the
	// reconciler create path does; resolvedWorkerSessionConfigWithConfig builds
	// runtime.Config directly and never routes through resolveTemplate
	// (gc-6bw8o).
	applyWorkerOverlayHints(&sessionCfg.Runtime.Hints, cfg, cityPath, template, resolved)
	return nil
}

func resolvedWorkerSessionConfigWithConfig(
	cityPath string,
	command string,
	provider string,
	workDir string,
	alias string,
	explicitName string,
	template string,
	title string,
	transport string,
	resolved *config.ResolvedProvider,
	metadata map[string]string,
	mcpServers []runtime.MCPServerConfig,
) (worker.ResolvedSessionConfig, error) {
	if resolved == nil {
		return worker.ResolvedSessionConfig{}, fmt.Errorf("resolved provider is required")
	}
	if transport == "acp" {
		var err error
		metadata, err = session.WithStoredMCPMetadata(
			metadata,
			firstNonEmptyGCString(metadata[session.MCPIdentityMetadataKey], metadata["agent_name"]),
			mcpServers,
		)
		if err != nil {
			return worker.ResolvedSessionConfig{}, err
		}
	}
	command = strings.TrimSpace(command)
	if command == "" {
		if transport == "acp" {
			command = strings.TrimSpace(resolved.ACPCommandString())
		} else {
			command = strings.TrimSpace(resolved.CommandString())
		}
	}
	providerName := strings.TrimSpace(resolved.Name)
	if providerName == "" {
		providerName = strings.TrimSpace(provider)
	}
	if command == "" {
		command = providerName
	}
	// Seed the city-anchored identity vars on top of the provider env
	// for the CLI create-mode path. Without this, `gc session` /
	// `gc session start` style direct creates land with SessionEnv
	// lacking GC_CITY / GC_CITY_PATH / GC_CITY_RUNTIME_DIR, and the
	// spawned shell cannot locate its city. Scope is projected by the caller
	// once the configured template and rig are known. Matches the resume-path
	// reseed at resolvedWorkerRuntimeWithConfigAndMetadata and the
	// API-side seeding in internal/api/session_resolved_config.go.
	// Regression for upstream gastownhall/gascity#101 (re-opened).
	//
	// The controller-only overlay goes last for the same reason it does in
	// template_resolve.go: resolved.Env is config-authored, so a provider spec
	// naming one of those keys would otherwise overwrite the empty value the
	// passthrough pinned. This resolver never routes through ScrubTokenEnv.
	sessionEnv := mergeEnv(providerProcessPassthroughEnv(), resolved.Env, processenv.ControllerOnlyEnvOverlay())
	if strings.TrimSpace(cityPath) != "" {
		sessionEnv = mergeEnv(sessionEnv, cityIdentityAnchorsForCity(cityPath))
	}
	return worker.NormalizeResolvedSessionConfig(worker.ResolvedSessionConfig{
		Alias:        alias,
		ExplicitName: explicitName,
		Template:     template,
		Title:        title,
		Transport:    transport,
		Metadata:     metadata,
		Runtime: worker.ResolvedRuntime{
			Command:    command,
			WorkDir:    workDir,
			Provider:   providerName,
			SessionEnv: sessionEnv,
			Resume: session.ProviderResume{
				ResumeFlag:    resolved.ResumeFlag,
				ResumeStyle:   resolved.ResumeStyle,
				ResumeCommand: resolved.ResumeCommand,
				SessionIDFlag: resolved.SessionIDFlag,
			},
			Hints: func() runtime.Config {
				hints := workerSessionCreateHints(resolved)
				hints.Env = sessionEnv
				hints.MCPServers = mcpServers
				overrides, _ := session.ParseTemplateOverrides(metadata) // a start refuses those it cannot read
				hints.PermissionRestriction = resolved.WrittenRestriction(overrides)
				return hints
			}(),
		},
	})
}

// resolvedWorkerSessionEnvWithConfig composes the complete environment for a
// worker create: workerSessionEnvParts' environment with its storage scope
// already projected.
func resolvedWorkerSessionEnvWithConfig(cityPath string, cfg *config.City, resolved *config.ResolvedProvider, template, qualifiedName, transport string) (map[string]string, error) {
	env, finalize := workerSessionEnvParts(cityPath, cfg, resolved, template, qualifiedName, transport)
	if finalize == nil {
		return env, nil
	}
	return finalize(env)
}

// workerSessionEnvParts composes the environment for worker create and resume
// paths, less the storage scope, which it returns as a finalizer for a
// configured agent. Workspace environment belongs between the ambient
// provider process context and provider-authored values, matching the
// canonical resolveTemplate layering. The program-status env (empty unless
// armed for transport) follows the provider and agent env, as on the template
// launch path (applyTemplateProgramStatus). Identity and controller-only
// overlays remain authoritative at the end.
//
// The scope projection reads the city's storage binding and may probe a
// managed Dolt server, so resume defers it to the operations that can start
// a runtime (worker.ResolvedRuntime.FinalizeStartEnv). A nil finalizer means
// no configured agent: the environment is complete.
func workerSessionEnvParts(cityPath string, cfg *config.City, resolved *config.ResolvedProvider, template, qualifiedName, transport string) (map[string]string, worker.SessionEnvFinalizer) {
	if resolved == nil {
		return nil, nil
	}
	var workspaceEnv, agentEnv map[string]string
	var finalize worker.SessionEnvFinalizer
	if cfg != nil {
		workspaceEnv = cfg.Workspace.Env
		if agentCfg := findSessionAgentByTemplate(cfg, template); agentCfg != nil && strings.TrimSpace(cityPath) != "" {
			agentEnv = agentCfg.Env
			qualifiedName = firstNonEmptyGCString(qualifiedName, agentCfg.QualifiedName(), template)
			finalize = workerSessionScopeFinalizer(cityPath, cfg, agentCfg, qualifiedName, expandEnvMap(workspaceEnv), expandEnvMap(resolved.Env), expandEnvMap(agentEnv))
		}
	}
	_, programStatusEnv := config.ProgramStatusLaunchFor(cfg, resolved, transport)
	sessionEnv := mergeEnv(
		providerProcessPassthroughEnv(),
		expandEnvMap(workspaceEnv),
		expandEnvMap(resolved.Env),
		expandEnvMap(agentEnv),
		expandEnvMap(programStatusEnv),
		processenv.ControllerOnlyEnvOverlay(),
	)
	if strings.TrimSpace(cityPath) != "" {
		sessionEnv = mergeEnv(sessionEnv, cityIdentityAnchorsForCity(cityPath))
	}
	if finalize == nil {
		processenv.PrependGCBinDirToPATH(sessionEnv, sessionEnv["GC_BIN"])
	}
	return sessionEnv, finalize
}

// workerSessionScopeFinalizer projects agentCfg's city or rig storage scope
// over a worker session environment, as template creation does
// (sessionScopeEnv), honoring an agent-authored BEADS_DIR. The controller-only
// and city identity overlays stay authoritative over the scope, and the gc
// binary's directory leads PATH.
func workerSessionScopeFinalizer(cityPath string, cfg *config.City, agentCfg *config.Agent, qualifiedName string, operatorLayers ...map[string]string) worker.SessionEnvFinalizer {
	return func(env map[string]string) (map[string]string, error) {
		ctx := sessionSetupContextForAgent(cityPath, cfg.EffectiveCityName(), qualifiedName, agentCfg, cfg.Rigs)
		scopeEnv, err := sessionScopeEnv(cityPath, ctx.Rig, ctx.RigRoot, ctx.RigRoot, cfg.Rigs)
		if err != nil {
			return nil, fmt.Errorf("agent %q: building session backend env: %w", qualifiedName, err)
		}
		withholdOperatorSetLibraryBackendEnv(scopeEnv, operatorLayers...)
		if beadsDir, ok := agentCfg.Env["BEADS_DIR"]; ok {
			scopeEnv["BEADS_DIR"] = processenv.ExpandSessionEnvValue(beadsDir)
		}
		out := mergeEnv(env, scopeEnv, processenv.ControllerOnlyEnvOverlay(), cityIdentityAnchorsForCity(cityPath))
		processenv.PrependGCBinDirToPATH(out, out["GC_BIN"])
		return out, nil
	}
}

// workerOperatorEnv returns the operator-authored environment a worker create
// or resume start merges into the session env: workspace, provider, and agent
// env, expanded as resolvedWorkerSessionEnvWithConfig expands them. It is what
// the start hands to Provider.Start as Config.OperatorEnv, so an adapter can
// tell configured values from the controller's inherited process context. The
// controller never hashes this config, so filling it moves no fingerprint.
func workerOperatorEnv(cfg *config.City, resolved *config.ResolvedProvider, template string) map[string]string {
	if resolved == nil {
		return nil
	}
	var workspaceEnv, agentEnv map[string]string
	if cfg != nil {
		workspaceEnv = cfg.Workspace.Env
		if agentCfg := findSessionAgentByTemplate(cfg, template); agentCfg != nil {
			agentEnv = agentCfg.Env
		}
	}
	return mergeEnv(expandEnvMap(workspaceEnv), expandEnvMap(resolved.Env), expandEnvMap(agentEnv))
}

func workerHandleForSessionWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, id string) (worker.Handle, error) {
	return workerHandleForSessionWithStaleKeyDetectionWaiter(cityPath, store, sp, cfg, id, nil)
}

func workerHandleForSessionWithStaleKeyDetectionWaiter(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	id string,
	waiter session.StaleKeyDetectionWaiter,
) (worker.Handle, error) {
	factory, err := workerFactoryWithStaleKeyDetectionWaiter(cityPath, store, sp, cfg, waiter)
	if err != nil {
		return nil, err
	}
	return factory.SessionByID(id)
}

func workerHandleForSessionTargetWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (worker.Handle, error) {
	return workerHandleForSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, target, nil)
}

func workerHandleForSessionTargetWithRuntimeHintsWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string, processNames []string) (worker.Handle, error) {
	sessions := beads.SessionStore{Store: store}
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, session.ErrSessionNotFound
	}
	factory, err := workerFactoryWithConfig(cityPath, store, sp, cfg)
	if err != nil {
		return nil, err
	}
	if store != nil {
		info, pr, exactErr := session.ResolveSessionRecordByExactID(sessions, target)
		if exactErr == nil {
			return factory.SessionByRecord(info, pr)
		}
		// target is not an exact bead ID: the name preference falls back to
		// live session_name/alias matches directly, without a second exact-id
		// probe (ResolveSessionID would otherwise repeat the Get above). Any
		// other exact-id error (a hard store failure, say) keeps the original
		// ResolveSessionID path, which carries its own exact-id probe and
		// error wrapping.
		if errors.Is(exactErr, session.ErrSessionNotFound) {
			if id, err := session.ResolveLiveSessionIDByName(sessions, target); err == nil {
				return factory.SessionByID(id)
			}
		} else if id, err := session.ResolveSessionID(sessions, target); err == nil {
			return factory.SessionByID(id)
		}
		if sp != nil {
			if sessionID, metaErr := sp.GetMeta(target, "GC_SESSION_ID"); metaErr == nil && strings.TrimSpace(sessionID) != "" {
				return factory.SessionByID(strings.TrimSpace(sessionID))
			}
		}
	}
	if sp == nil {
		return nil, session.ErrSessionNotFound
	}
	providerName := target
	if liveProvider, err := sp.GetMeta(target, "GC_PROVIDER"); err == nil && strings.TrimSpace(liveProvider) != "" {
		providerName = strings.TrimSpace(liveProvider)
	}
	return factory.RuntimeHandle(target, providerName, "", processNames)
}

func runtimeWorkerHandleWithConfig(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	sessionName string,
	providerName string,
	transport string,
	processNames []string,
) (worker.Handle, error) {
	factory, err := workerFactoryWithConfig(cityPath, store, sp, cfg)
	if err != nil {
		return nil, err
	}
	return factory.RuntimeHandle(sessionName, providerName, transport, processNames)
}

// sessionActor is kind's Actor on cityPath. A cityPath that names no city
// directory gives an Actor with no City, whose verbs that take the runtime
// lease refuse with session.ErrRuntimeLeaseNoCity.
func sessionActor(kind session.ActorKind, cityPath string) session.Actor {
	city, _ := session.NewCityDir(cityPath)
	return session.Actor{Kind: kind, City: city}
}

// workerKillSessionTargetWithConfig is an operator's kill: it waits for the
// session's runtime lease (CONTRACT O3).
func workerKillSessionTargetWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) error {
	return workerKillSessionTargetCtx(context.Background(), sessionActor(session.ActorOperator, cityPath), cityPath, store, sp, cfg, target)
}

// controllerKillSessionRow is the controller's kill of the row it decided
// on (legacyAct.Stop): it never waits for the runtime lease, and once it
// holds the lease it reads the row fresh and stops only while the row still
// carries decided's facts (sessionpkg.FactsLegacyKill); otherwise it returns
// session.ErrKillPremiseMoved, which the caller defers like a busy lease.
func controllerKillSessionRow(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, decided session.Info) error {
	return legacyAct{cityPath: cityPath, store: store, sp: sp, cfg: cfg}.Stop(session.Decide(decided, session.FactsLegacyKill))
}

// controllerKillRowCtx is a controller kill by by (ActorController, and
// by.Lease when the caller holds one), under ctx's kill premise, resolved
// strictly by the row's ID: a row that does not resolve (gone, unreadable) is
// an error the caller defers on, never a runtime handle named after the ID.
func controllerKillRowCtx(ctx context.Context, by session.Actor, cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, id string) error {
	if store == nil || strings.TrimSpace(id) == "" {
		return fmt.Errorf("controller kill: no session row to resolve (id %q)", id)
	}
	handle, err := workerHandleForSessionWithConfig(cityPath, store, sp, cfg, id)
	if err != nil {
		return err
	}
	return handle.Kill(ctx, by)
}

// workerKillSessionTargetCtx kills target in by's lease mode.
func workerKillSessionTargetCtx(ctx context.Context, by session.Actor, cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) error {
	handle, err := workerHandleForSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return err
	}
	return handle.Kill(ctx, by)
}

// workerStopSessionTargetForShutdownWithConfig is the city stop/restart sweep's
// stop. It is separate from workerStopSessionTargetWithConfig so the draining
// latitude reaches only the sweep and never a targeted operator command.
func workerStopSessionTargetForShutdownWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) error {
	handle, err := workerHandleForSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return err
	}
	return handle.StopForShutdown(context.Background())
}

func workerInterruptSessionTargetWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) error {
	handle, err := workerHandleForSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return err
	}
	return handle.Interrupt(context.Background(), worker.InterruptRequest{})
}

func workerObserveSessionTargetWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (worker.LiveObservation, error) {
	return workerObserveSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, target, nil)
}

func workerObserveSessionTargetWithRuntimeHintsWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string, processNames []string) (worker.LiveObservation, error) {
	handle, err := workerHandleForSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, target, processNames)
	if err != nil {
		return worker.LiveObservation{}, err
	}
	return worker.ObserveHandle(context.Background(), handle)
}

func workerSessionTargetRunningWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (bool, error) {
	obs, err := workerObserveSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return false, err
	}
	return obs.Running, nil
}

func workerSessionTargetAliveWithConfig(store beads.Store, sp runtime.Provider, cfg *config.City, target string, processNames []string) (bool, error) {
	obs, err := workerObserveSessionTargetWithRuntimeHintsWithConfig("", store, sp, cfg, target, processNames)
	if err != nil {
		return false, err
	}
	return obs.Alive, nil
}

// workerSessionTargetAttachedWithConfig reports whether target has an attached
// terminal. An attachment probe that could not tell answers (true, err) with
// err wrapping runtime.ErrRuntimeUnavailable, so a destructive caller holds.
func workerSessionTargetAttachedWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (bool, error) {
	obs, err := workerObserveSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return false, err
	}
	if obs.AttachedErr != nil {
		return true, attachProbeUnavailable(target, obs.AttachedErr)
	}
	return obs.Attached, nil
}

// attachmentHolds reports whether a destructive action against name must hold
// because a human may be attached: the probe answered attached, or it could
// not tell. In the second case err is the probe error, wrapping
// runtime.ErrRuntimeUnavailable. A vanished session (runtime.ErrSessionNotFound)
// is not attached and answers (false, nil).
func attachmentHolds(sp runtime.Provider, name string) (bool, error) {
	attached, err := runtime.IsAttachedWithError(sp, name)
	if !runtime.AttachProbeHolds(attached, err) {
		return false, nil
	}
	if err != nil {
		return true, attachProbeUnavailable(name, err)
	}
	return true, nil
}

// attachProbeUnavailable names an attachment probe failure as "unknown" for
// callers that defer on runtime.ErrRuntimeUnavailable.
func attachProbeUnavailable(name string, err error) error {
	if errors.Is(err, runtime.ErrRuntimeUnavailable) {
		return fmt.Errorf("observe attachment for %q: %w", name, err)
	}
	return fmt.Errorf("observe attachment for %q: %w: %w", name, runtime.ErrRuntimeUnavailable, err)
}

func workerSessionTargetLastActivityWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (time.Time, error) {
	obs, err := workerObserveSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return time.Time{}, err
	}
	if obs.LastActivity == nil {
		return time.Time{}, nil
	}
	return *obs.LastActivity, nil
}

func workerSessionTargetPeekWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string, lines int, processNames []string) (string, error) {
	handle, err := workerHandleForSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, target, processNames)
	if err != nil {
		return "", err
	}
	return handle.Peek(context.Background(), lines)
}

func workerSessionTargetPendingWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string) (*worker.PendingInteraction, error) {
	handle, err := workerHandleForSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return nil, err
	}
	return handle.Pending(context.Background())
}

func workerRespondSessionTargetWithConfig(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string, response worker.InteractionResponse) error {
	handle, err := workerHandleForSessionTargetWithConfig(cityPath, store, sp, cfg, target)
	if err != nil {
		return err
	}
	return handle.Respond(context.Background(), response)
}

func resolvedWorkerRuntimeWithConfig(cityPath string, cfg *config.City, info session.Info, sessionKind string) (*worker.ResolvedRuntime, error) {
	return resolvedWorkerRuntimeWithConfigAndMetadata(cityPath, cfg, info, sessionKind, nil)
}

func resolvedWorkerRuntimeWithConfigAndMetadata(cityPath string, cfg *config.City, info session.Info, sessionKind string, metadata map[string]string) (*worker.ResolvedRuntime, error) {
	if cfg == nil {
		return nil, nil
	}
	resolved, configuredTransport, missing := resolveWorkerRuntimeProviderWithConfigAndMetadata(cfg, info, sessionKind, metadata)
	launch, workRefusal := session.WithWorkPermissions(resolved, metadata)
	if resolved == nil {
		return worker.RefusedRuntime(info, cmp.Or(missing.StartRefusal(nil, info, "", ""), workRefusal)), nil
	}
	transport := resolvedWorkerRuntimeTransport(info, resolved, configuredTransport, metadata)
	if transport == "" && startedConfigHashProvesWorkerACPTransport(cityPath, cfg, info, sessionKind, resolved, metadata, configuredTransport) {
		transport = "acp"
	}
	if transport == "" && legacyWorkerACPTransportAmbiguous(resolved, configuredTransport, info.Command, metadata) {
		return nil, fmt.Errorf("legacy session transport is ambiguous: recreate the stopped session or resume it while ACP metadata can still be persisted")
	}

	command := resolvedWorkerRuntimeCommandForTransport(cityPath, resolved, transport, info.Command, info.Provider, launch)
	command, startRefusal := session.PermittedCommand(cityPath, resolved, transport, command, launch)

	workDir := strings.TrimSpace(info.WorkDir)
	if workDir == "" {
		workDir = cityPath
	}
	mcpServers, err := resumeRuntimeMCPServersWithConfig(cityPath, cfg, info, resolved, transport, metadata)
	if err != nil {
		return nil, err
	}
	resumeCommand := firstNonEmptyGCString(resolved.ResumeCommand, session.PermittedResumeCommand(resolved, command, info))
	if overrides, err := session.ParseTemplateOverrides(launch); err == nil && strings.TrimSpace(resumeCommand) != "" {
		resumeProvider := *resolved
		resumeProvider.ResumeCommand = resumeCommand
		if command, err := config.BuildProviderResumeCommand(&resumeProvider, overrides); err == nil && strings.TrimSpace(command) != "" {
			resumeCommand = command
		}
	}
	startRefusal = cmp.Or(startRefusal, workRefusal, missing.StartRefusal(resolved, info, command, resumeCommand))
	// Reseed the city-anchored identity vars (GC_CITY, GC_CITY_PATH,
	// GC_CITY_RUNTIME_DIR) on top of the provider env. Without this,
	// session restart paths drop the city anchor and the spawned shell
	// cannot locate its city. The agent's storage scope, which template
	// creation projects, is restored by worker.ResolvedRuntime.FinalizeStartEnv
	// when an operation starts the runtime, so a fresh runtime routes to the
	// correct bead store.
	// Regression for upstream gastownhall/gascity#101 (re-opened).
	//
	// Identity-only (no GC_CONTROL_DISPATCHER_TRACE_DEFAULT): the
	// dispatcher trace path is per-dispatcher-qualified and must not be
	// overwritten with the city-uniform default here. template_resolve.go
	// owns the qualified override for the CLI create path.
	sessionEnv, finalizeStartEnv := workerSessionEnvParts(cityPath, cfg, resolved, info.Template, firstNonEmptyGCString(info.AgentName, info.Template), transport)
	programStatusArm, _ := config.ProgramStatusLaunchFor(cfg, resolved, transport)
	// Resolve session_live so resumed sessions get re-themed (status bar,
	// keybindings) the same way reconciler-started sessions do. Without this,
	// `gc session attach` recreates the tmux runtime with an empty
	// Hints.SessionLive, doStartSession's runSessionLive early-returns, and
	// the session_live theme/keybinding hooks never run. The setup context is
	// built via the reconciler's own sessionSetupContextForAgent() so
	// {{.Rig}}/{{.RigRoot}}/{{.AgentBase}} expand correctly. See ga-vtkhi.
	qualifiedName := firstNonEmptyGCString(info.AgentName, info.Template)
	var sessionLive []string
	if agentCfg := findSessionAgentByTemplate(cfg, info.Template); agentCfg != nil && len(agentCfg.SessionLive) > 0 {
		setupCtx := sessionSetupContextForAgent(cityPath, cfg.EffectiveCityName(), qualifiedName, agentCfg, cfg.Rigs)
		setupCtx.Session = info.SessionName
		setupCtx.WorkDir = workDir
		setupCtx.ConfigDir = resolveConfigDir(cityPath, agentCfg.SourceDir)
		sessionLive = expandSessionSetup(agentCfg.SessionLive, setupCtx)
	}
	// Project the resolved hint subset through the single StartupHints →
	// runtime.Config mapping (gc-0tna7), then layer the caller-owned
	// WorkDir/Env/MCPServers. SessionLive is resolved above (ga-vtkhi) so
	// resumed sessions re-theme; closing the remaining create-time field gap
	// is the internal/worker.Factory population follow-up.
	runtimeHints := agent.StartupHints{
		Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
		ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
		ReadyDelayMs:           resolved.ReadyDelayMs,
		NotReadyMarkers:        resolved.NotReadyMarkers,
		ProcessNames:           resolved.ProcessNames,
		EmitsPermissionWarning: resolved.EmitsPermissionWarning,
		AcceptStartupDialogs:   resolved.AcceptStartupDialogs,
		SessionLive:            sessionLive,
		ProgramStatus:          programStatusArm,
	}.ToRuntimeConfig()
	runtimeHints.WorkDir = workDir
	runtimeHints.Env = sessionEnv
	runtimeHints.OperatorEnv = workerOperatorEnv(cfg, resolved, info.Template)
	runtimeHints.MCPServers = mcpServers
	launchOverrides, _ := session.ParseTemplateOverrides(launch) // startRefusal has the error
	runtimeHints.PermissionRestriction = resolved.WrittenRestriction(launchOverrides)
	// Stage provider-overlay hooks on resume the same way the reconciler create
	// path does; this resume resolver builds runtime.Config directly and never
	// routes through resolveTemplate (gc-6bw8o).
	applyWorkerOverlayHints(&runtimeHints, cfg, cityPath, info.Template, resolved)
	// Deliver the startup prompt the way the reconciler's resume does: this
	// resolver builds runtime.Config directly, so without it a resumed launch
	// leaves the SessionStart hook as the only carrier of the prompt (ga-4k4zfk).
	runtimeHints, err = startupPromptCity{path: cityPath, cfg: cfg, stderr: os.Stderr}.applyTo(info, resolved, transport, runtimeHints)
	if err != nil {
		return nil, err
	}
	return &worker.ResolvedRuntime{
		Command:    command,
		WorkDir:    workDir,
		Provider:   resolvedWorkerRuntimeProviderLabel(resolved, transport, info),
		SessionEnv: sessionEnv,
		Hints:      runtimeHints,
		// Handle construction (peek, kill, live-only nudges) must not pay
		// for or fail on the storage-scope projection; only operations that
		// can start the runtime apply it.
		FinalizeStartEnv: finalizeStartEnv,
		Resume: session.ProviderResume{
			ResumeFlag:    firstNonEmptyGCString(resolved.ResumeFlag, info.ResumeFlag),
			ResumeStyle:   firstNonEmptyGCString(resolved.ResumeStyle, info.ResumeStyle),
			ResumeCommand: resumeCommand,
			SessionIDFlag: resolved.SessionIDFlag,
		},
		StartRefusal: startRefusal,
	}, nil
}

func resolvedWorkerRuntimeProviderLabel(resolved *config.ResolvedProvider, transport string, info session.Info) string {
	if strings.TrimSpace(configuredWorkerRuntimeCommand(resolved, transport)) != "" {
		return firstNonEmptyGCString(resolved.Name, info.Provider)
	}
	return firstNonEmptyGCString(info.Provider, resolved.Name)
}

func resolvedWorkerRuntimeCommandForTransport(cityPath string, resolved *config.ResolvedProvider, transport, storedCommand, fallbackProvider string, metadata map[string]string) string {
	command := strings.TrimSpace(storedCommand)
	configuredCommand := configuredWorkerRuntimeCommand(resolved, transport)
	if configuredCommand == "" {
		return firstNonEmptyGCString(command, fallbackProvider, resolved.Name)
	}
	desiredCommand := configuredCommand
	if optionOverrides, err := session.ParseTemplateOverrides(metadata); err == nil {
		if launchCommand, err := config.BuildProviderLaunchCommand(cityPath, resolved, optionOverrides, transport); err == nil {
			desiredCommand = firstNonEmptyGCString(launchCommand.Command, configuredCommand, resolved.Name)
			if shouldPreserveStoredRuntimeCommandForTransport(command, desiredCommand, transport, optionOverrides) {
				desiredCommand = command
			}
		} else {
			log.Printf("WARNING: unhonored option pin (%v); launching without schema flags", err)
		}
	}
	if !shouldPreserveStoredRuntimeCommand(command, desiredCommand) {
		command = desiredCommand
	}
	return firstNonEmptyGCString(command, fallbackProvider, resolved.Name)
}

func configuredWorkerRuntimeCommand(resolved *config.ResolvedProvider, transport string) string {
	if resolved == nil {
		return ""
	}
	if transport == "acp" && (strings.TrimSpace(resolved.ACPCommand) != "" || resolved.ACPArgs != nil) {
		return strings.TrimSpace(resolved.ACPCommandString())
	}
	if strings.TrimSpace(resolved.Command) != "" {
		return strings.TrimSpace(resolved.CommandString())
	}
	return ""
}

func shouldPreserveStoredRuntimeCommand(storedCommand, resolvedCommand string) bool {
	storedCommand = strings.TrimSpace(storedCommand)
	if storedCommand == "" {
		return false
	}
	resolvedCommand = strings.TrimSpace(resolvedCommand)
	if resolvedCommand == "" {
		return true
	}
	// A bare stored command (just the provider binary) lacks schema
	// defaults like --dangerously-skip-permissions and the --settings
	// path. Rebuild from the current config instead of preserving it.
	// See #799: pool-agent sessions resumed through the control-
	// dispatcher path wedged on interactive permission prompts because
	// the bare stored command was preserved without re-injecting flags.
	if storedCommand == resolvedCommand {
		return false
	}
	return strings.HasPrefix(storedCommand, resolvedCommand+" ")
}

func shouldPreserveStoredRuntimeCommandForTransport(storedCommand, resolvedCommand, _ string, optionOverrides map[string]string) bool {
	if shouldPreserveStoredRuntimeCommand(storedCommand, resolvedCommand) {
		return true
	}
	if len(optionOverrides) == 0 && storedCommandHasSettingsArg(storedCommand) && sameRuntimeCommandExecutable(storedCommand, resolvedCommand) {
		return true
	}
	return false
}

func sameRuntimeCommandExecutable(storedCommand, resolvedCommand string) bool {
	storedFields := strings.Fields(strings.TrimSpace(storedCommand))
	resolvedFields := strings.Fields(strings.TrimSpace(resolvedCommand))
	if len(storedFields) == 0 || len(resolvedFields) == 0 {
		return false
	}
	return storedFields[0] == resolvedFields[0]
}

func storedCommandHasSettingsArg(command string) bool {
	return strings.Contains(" "+strings.TrimSpace(command)+" ", " --settings ")
}

func storedWorkerSessionProvesACPTransport(resolved *config.ResolvedProvider, configuredTransport, storedCommand string, metadata map[string]string) bool {
	if metadata != nil {
		if strings.TrimSpace(metadata[session.MCPIdentityMetadataKey]) != "" ||
			strings.TrimSpace(metadata[session.MCPServersSnapshotMetadataKey]) != "" {
			return true
		}
		if strings.TrimSpace(configuredTransport) == "acp" && legacyWorkerResumeMetadataProvesACPTransport(metadata) {
			return true
		}
	}
	if resolved == nil {
		return false
	}
	acpCommand := strings.TrimSpace(resolved.ACPCommandString())
	defaultCommand := strings.TrimSpace(resolved.CommandString())
	if acpCommand == "" || acpCommand == defaultCommand {
		return false
	}
	return shouldPreserveStoredRuntimeCommand(storedCommand, acpCommand)
}

func legacyWorkerResumeMetadataProvesACPTransport(metadata map[string]string) bool {
	if metadata == nil {
		return false
	}
	return strings.TrimSpace(metadata["resume_command"]) != "" ||
		strings.TrimSpace(metadata["resume_flag"]) != "" ||
		strings.TrimSpace(metadata["session_key"]) != ""
}

func legacyWorkerACPTransportAmbiguous(resolved *config.ResolvedProvider, configuredTransport, storedCommand string, metadata map[string]string) bool {
	if strings.TrimSpace(configuredTransport) != "acp" || resolved == nil {
		return false
	}
	if storedWorkerSessionProvesACPTransport(resolved, configuredTransport, storedCommand, metadata) {
		return false
	}
	acpCommand := strings.TrimSpace(resolved.ACPCommandString())
	defaultCommand := strings.TrimSpace(resolved.CommandString())
	if acpCommand == "" || acpCommand != defaultCommand {
		return false
	}
	storedCommand = strings.TrimSpace(storedCommand)
	return storedCommand == "" || sameRuntimeCommandExecutable(storedCommand, defaultCommand)
}

func startedConfigHashProvesWorkerACPTransport(
	cityPath string,
	cfg *config.City,
	info session.Info,
	_ string,
	resolved *config.ResolvedProvider,
	metadata map[string]string,
	configuredTransport string,
) bool {
	if cfg == nil || resolved == nil || metadata == nil || strings.TrimSpace(configuredTransport) != "acp" {
		return false
	}
	startedHash := strings.TrimSpace(metadata["started_config_hash"])
	if startedHash == "" {
		return false
	}
	acpCommand := resolvedWorkerRuntimeCommandForTransport(cityPath, resolved, "acp", info.Command, info.Provider, metadata)
	defaultCommand := resolvedWorkerRuntimeCommandForTransport(cityPath, resolved, "", info.Command, info.Provider, metadata)
	mcpServers, err := resolvedRuntimeMCPServersWithConfig(
		cityPath,
		cfg,
		info.Alias,
		info.Template,
		firstNonEmptyGCString(info.Provider, resolved.Name, info.Template),
		firstNonEmptyGCString(info.WorkDir, cityPath),
		"acp",
		metadata,
	)
	if err != nil {
		return false
	}
	acpHash := runtime.CoreFingerprint(runtime.Config{
		Command:    acpCommand,
		Lifecycle:  runtime.Lifecycle(resolved.Lifecycle),
		Env:        resolved.Env,
		MCPServers: mcpServers,
	})
	defaultHash := runtime.CoreFingerprint(runtime.Config{
		Command:   defaultCommand,
		Lifecycle: runtime.Lifecycle(resolved.Lifecycle),
		Env:       resolved.Env,
	})
	if acpHash == defaultHash {
		return false
	}
	return startedHash == acpHash
}

func resolvedWorkerRuntimeTransport(info session.Info, resolved *config.ResolvedProvider, configuredTransport string, metadata map[string]string) string {
	if transport := strings.TrimSpace(info.Transport); transport != "" {
		return transport
	}
	if strings.TrimSpace(info.Provider) == "acp" {
		return "acp"
	}
	if storedWorkerSessionProvesACPTransport(resolved, configuredTransport, info.Command, metadata) {
		return "acp"
	}
	if strings.TrimSpace(configuredTransport) == config.SessionTransportTmux {
		return config.SessionTransportTmux
	}
	if strings.TrimSpace(info.Command) == "" {
		return strings.TrimSpace(configuredTransport)
	}
	return ""
}

func resolveWorkerRuntimeProviderWithConfig(cfg *config.City, info session.Info, sessionKind string) (*config.ResolvedProvider, string) {
	resolved, transport, _ := resolveWorkerRuntimeProviderWithConfigAndMetadata(cfg, info, sessionKind, nil)
	return resolved, transport
}

func resolveWorkerRuntimeProviderWithConfigAndMetadata(cfg *config.City, info session.Info, sessionKind string, metadata map[string]string) (*config.ResolvedProvider, string, session.MissingAgent) {
	var missing session.MissingAgent
	if cfg == nil {
		return nil, "", missing
	}
	found, foundAgent := resolveAgentIdentity(cfg, info.Template, "")
	if session.UseAgentTemplateForProviderResolution(sessionKind, metadata, info.Provider, found.Provider, true) {
		if foundAgent {
			resolved, err := config.ResolveProvider(&found, &cfg.Workspace, cfg.Providers, exec.LookPath)
			if err == nil {
				return resolved, config.ResolveSessionCreateTransport(found.Session, resolved), missing
			}
			missing.Err = err
		}
		missing.Gone = !foundAgent
	}
	if resolved := resolveProviderByName(cfg, info.Provider, info.Template); resolved != nil {
		return resolved, strings.TrimSpace(resolved.ProviderSessionCreateTransport()), missing
	}
	return nil, "", missing
}

// resolveProviderByName resolves the provider a session no agent template
// resolves for runs, by name: the first of names (its stored provider, then
// its template) that resolves against cfg's provider catalog, nil when none
// does.
func resolveProviderByName(cfg *config.City, names ...string) *config.ResolvedProvider {
	if cfg == nil {
		return nil
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if resolved, err := config.ResolveProvider(&config.Agent{Provider: name}, &cfg.Workspace, cfg.Providers, exec.LookPath); err == nil {
			return resolved
		}
	}
	return nil
}

func workerDeliveryIntentForSubmitIntent(intent session.SubmitIntent) worker.DeliveryIntent {
	switch intent {
	case session.SubmitIntentFollowUp:
		return worker.DeliveryIntentFollowUp
	case session.SubmitIntentInterruptNow:
		return worker.DeliveryIntentInterruptNow
	default:
		return worker.DeliveryIntentDefault
	}
}

func workerNudgeDeliveryForMode(mode nudgeDeliveryMode) (worker.NudgeDelivery, bool) {
	switch mode {
	case nudgeDeliveryImmediate:
		return worker.NudgeDeliveryImmediate, true
	case nudgeDeliveryWaitIdle:
		return worker.NudgeDeliveryWaitIdle, true
	default:
		return "", false
	}
}

func firstNonEmptyGCString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
