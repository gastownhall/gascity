package api

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/materialize"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/worker"
)

// cityAnchoredSessionEnv returns the provider process baseline merged with the
// configured workspace env, resolved provider/agent env, the three
// city-anchored env vars (GC_CITY, GC_CITY_PATH, GC_CITY_RUNTIME_DIR), and the
// canonical path to the running gc binary. Later layers win, matching the
// create-time precedence in cmd/gc/template_resolve.go: workspace env is the
// lowest config layer, provider/agent env can override it, and runtime-owned
// city anchors plus GC_BIN are authoritative. TOML-sourced workspace and
// provider values support the same $VAR expansion as the CLI launch path.
//
// As the final step — mirroring the CLI env finalization in template_resolve.go
// — the gc binary's directory is prepended to PATH so a bare `gc` in the
// session resolves to this binary rather than a colliding one, and
// GC_CONTROLLER_TOKEN is scrubbed so the controller-only token never reaches a
// managed session even when a workspace/provider env entry expands to it.
// Scrubbed means PINNED EMPTY, not absent: a managed session inherits the
// controller's environment, so an omitted key is an inherited key
// (processenv.ControllerOnlyEnvKeys).
//
// Without these anchors, sessions spawned or restarted via the API code
// paths cannot locate their city. Rig-scoped env remains a separate
// create-time contract owned by template_resolve.go. Regression for upstream
// gastownhall/gascity#101 (re-opened).
//
// NOTE: This intentionally seeds only the three identity anchors and
// *not* GC_CONTROL_DISPATCHER_TRACE_DEFAULT. The dispatcher trace path
// must be qualified per-dispatcher (template_resolve.go does this for
// the CLI create path); seeding the city-uniform default here would
// regress per-dispatcher trace files for control-dispatcher sessions
// restarted through the API. Dispatcher-trace handling stays the
// responsibility of the caller that knows the qualified agent name.
//
// If the merged baseline+workspace+provider env already targets a remote
// city (GC_CITY_URL or GC_CITY_CONTEXT set), the local city anchors are
// PINNED EMPTY — withheld, not absent. Seeding them alongside a remote
// target makes the nested gc binary in that session fail closed with
// "conflicting targets" (cmd/gc/remote_target.go's local-vs-remote guard),
// but merely omitting them does not clear them: this env is an overlay on
// an environment the session already inherits (the tmux server's global env,
// or os.Environ() on the subprocess path), so an omitted key is an inherited
// key. An empty value is what the adapters honor as withholding — the tmux
// adapter turns it into an `env -u KEY` prefix, and the subprocess adapter
// drops the inherited entry. GC_CITY_ROOT is pinned too even though
// citylayout.CityIdentityEnvMap never seeds it, because the guard trips on it
// and nothing else clears an inherited value.
func cityAnchoredSessionEnv(cityPath string, workspaceEnv, providerEnv map[string]string) map[string]string {
	baseline := processenv.ProviderProcessPassthroughEnv()
	gcBin, _ := os.Executable()

	out := make(map[string]string, len(baseline)+len(workspaceEnv)+len(providerEnv)+4)
	for k, v := range baseline {
		out[k] = v
	}
	for k, v := range workspaceEnv {
		out[k] = processenv.ExpandSessionEnvValue(v)
	}
	for k, v := range providerEnv {
		out[k] = processenv.ExpandSessionEnvValue(v)
	}

	remoteTargeted := strings.TrimSpace(out["GC_CITY_URL"]) != "" || strings.TrimSpace(out["GC_CITY_CONTEXT"]) != ""
	anchors := citylayout.CityIdentityEnvMap(cityPath)
	if remoteTargeted {
		anchors = map[string]string{
			"GC_CITY":             "",
			"GC_CITY_PATH":        "",
			"GC_CITY_ROOT":        "",
			"GC_CITY_RUNTIME_DIR": "",
		}
	}
	if len(baseline) == 0 && len(workspaceEnv) == 0 && len(providerEnv) == 0 && len(anchors) == 0 && gcBin == "" {
		return nil
	}
	for k, v := range anchors {
		out[k] = v
	}
	if gcBin != "" {
		out["GC_BIN"] = gcBin
		processenv.PrependGCBinDirToPATH(out, gcBin)
	}
	return convergence.ScrubTokenEnv(out)
}

// withOperatorEnv sets hints.OperatorEnv to the operator-authored layers an API
// start merges into its session env: workspace env, then provider env, expanded
// like the baseline. Generated plumbing (city anchors, GC_BIN) and the
// program-status forced env are not operator-authored and stay out. The API
// baseline is launch-only, so this moves no stored or desired fingerprint.
func withOperatorEnv(hints runtime.Config, workspaceEnv map[string]string, resolved *config.ResolvedProvider) runtime.Config {
	var providerEnv map[string]string
	if resolved != nil {
		providerEnv = resolved.Env
	}
	if len(workspaceEnv)+len(providerEnv) == 0 {
		return hints
	}
	operator := make(map[string]string, len(workspaceEnv)+len(providerEnv))
	for _, layer := range []map[string]string{workspaceEnv, providerEnv} {
		for k, v := range layer {
			operator[k] = processenv.ExpandSessionEnvValue(v)
		}
	}
	hints.OperatorEnv = operator
	return hints
}

func configuredWorkspaceSessionEnv(cfg *config.City) map[string]string {
	if cfg == nil {
		return nil
	}
	return cfg.Workspace.Env
}

var errAmbiguousLegacyACPTransport = errors.New("legacy session transport is ambiguous")

func (s *Server) sessionLogPaths() []string {
	if s.sessionLogSearchPaths != nil {
		return s.sessionLogSearchPaths
	}
	cfg := s.state.Config()
	if cfg == nil {
		return worker.DefaultSearchPaths()
	}
	return worker.MergeSearchPaths(cfg.Daemon.ObservePaths)
}

// configuredProgramStatusMode is the city's [session] program_status switch;
// a nil config reads as off.
func configuredProgramStatusMode(cfg *config.City) runtime.ProgramStatusMode {
	if cfg == nil {
		return runtime.ProgramStatusOff
	}
	return cfg.Session.ProgramStatusMode()
}

// sessionProgramStatus derives a session's program-status capture arm and its
// provider-authored env layer. The arm is the provider's switch-independent
// declaration, which the leaf arms only under its live switch; the env is the
// resolved provider env followed, under switch mode shadow or on, by the
// binding's forced env (config.ProgramStatusBinding.Launch). The city anchors cityAnchoredSessionEnv writes
// after this layer cannot collide with it, because config rejects binding env
// keys in gc's own namespaces (GC_*, BEADS_*, BD_*, GT_ROOT). The resolved
// provider is never mutated.
func sessionProgramStatus(mode runtime.ProgramStatusMode, resolved *config.ResolvedProvider, transport string) (runtime.ProgramStatusArm, map[string]string) {
	arm, env := resolved.ProgramStatus.Launch(mode, transport == config.SessionTransportACP)
	if len(env) == 0 {
		return arm, resolved.Env
	}
	merged := make(map[string]string, len(resolved.Env)+len(env))
	maps.Copy(merged, resolved.Env)
	maps.Copy(merged, env)
	return arm, merged
}

func sessionCreateHints(resolved *config.ResolvedProvider, sessionEnv map[string]string, mcpServers []runtime.MCPServerConfig, programStatus runtime.ProgramStatusArm) runtime.Config {
	return runtime.Config{
		ProviderName:           config.ProviderLaunchFamily(resolved),
		Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
		ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
		ReadyDelayMs:           resolved.ReadyDelayMs,
		NotReadyMarkers:        resolved.NotReadyMarkers,
		ProcessNames:           resolved.ProcessNames,
		EmitsPermissionWarning: resolved.EmitsPermissionWarning,
		AcceptStartupDialogs:   resolved.AcceptStartupDialogs,
		// API session-create path (dashboard / real-world-app), NOT the
		// `gc session new` CLI seam — the CLI resolves MouseOn in cmd/gc
		// (workerSessionCreateHints + templateParamsToConfig, ga-c4w). MouseOn
		// lets the runtime skip disableMouseAndActivity so the tmux wheel drives
		// copy-mode scrollback. Agent-kind sessions can also flow through here,
		// but they are CreateModeDeferred and re-resolved mouse-off by the
		// reconciler, so this unconditional default never enables mouse on a
		// polled agent (ga-c4w).
		MouseOn:       true,
		Env:           sessionEnv,
		MCPServers:    mcpServers,
		ProgramStatus: programStatus,
	}
}

func legacySessionKind(metadata map[string]string) string {
	if metadata == nil {
		return ""
	}
	return strings.TrimSpace(metadata["real_world_app_session_kind"])
}

// sessionResumeHints builds the resume runtime hints. The interactive flag gates
// MouseOn: only an interactive, human-attached resume (session_origin=manual)
// keeps the tmux wheel→copy-mode scrollback alive across suspend/resume +
// crash-restart, symmetric with sessionCreateHints and the create path's
// session_origin=="manual" gate in templateParamsToConfig (ga-c4w finding #2).
//
// A controller-polled pool/headless agent resolves mouse-OFF here. The resume
// seam must never re-enable mouse on a polled session: the original assumption
// that "headless agents re-resolve MouseOn mouse-off downstream via
// template_resolve.go" does NOT hold for the API worker-factory resume path
// (resolveWorkerSessionRuntimeWithMetadata builds runtime.Config directly and
// never routes through template_resolve.go), so an unconditional MouseOn=true
// leaked mouse-on onto resumed pool agents and broke ga-c4w's controller-poll
// -safety invariant (regression ga-g7go).
func sessionResumeHints(resolved *config.ResolvedProvider, workDir string, sessionEnv map[string]string, mcpServers []runtime.MCPServerConfig, interactive bool, programStatus runtime.ProgramStatusArm) runtime.Config {
	return runtime.Config{
		ProviderName:           config.ProviderLaunchFamily(resolved),
		WorkDir:                workDir,
		Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
		ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
		ReadyDelayMs:           resolved.ReadyDelayMs,
		NotReadyMarkers:        resolved.NotReadyMarkers,
		ProcessNames:           resolved.ProcessNames,
		EmitsPermissionWarning: resolved.EmitsPermissionWarning,
		AcceptStartupDialogs:   resolved.AcceptStartupDialogs,
		MouseOn:                interactive,
		Env:                    sessionEnv,
		MCPServers:             mcpServers,
		ProgramStatus:          programStatus,
	}
}

// sessionResumeInteractive reports whether a resumed session is interactive and
// human-attached (session_origin=manual) versus a controller-polled pool/headless
// agent. It mirrors the create-path gate templateParamsSessionOrigin(tp)=="manual"
// in templateParamsToConfig so the resume seam resolves MouseOn the same way the
// create seam does. Unknown/empty origins default to non-interactive: the safe
// direction is never to enable mouse on a polled agent (ga-c4w poll-safety,
// ga-g7go regression fix).
func sessionResumeInteractive(metadata map[string]string) bool {
	if metadata == nil {
		return false
	}
	return strings.TrimSpace(metadata["session_origin"]) == "manual"
}

func resumeSessionIdentity(info session.Info, metadata map[string]string) string {
	if metadata != nil {
		if identity := strings.TrimSpace(metadata[session.MCPIdentityMetadataKey]); identity != "" {
			return identity
		}
	}
	return firstNonEmptyString(info.AgentName, info.Alias, info.Template, info.Provider)
}

func (s *Server) resumeSessionMCPServers(info session.Info, metadata map[string]string, resolved *config.ResolvedProvider, workDir, transport string) ([]runtime.MCPServerConfig, error) {
	if resolved == nil {
		return nil, nil
	}
	mcpServers, err := s.sessionMCPServers(
		info.Template,
		firstNonEmptyString(info.Provider, resolved.Name),
		resumeSessionIdentity(info, metadata),
		workDir,
		transport,
		"",
		metadata,
	)
	if err == nil {
		return mcpServers, nil
	}
	runtimeSnapshot, loadErr := session.LoadRuntimeMCPServersSnapshot(s.state.CityPath(), info.ID)
	if loadErr != nil {
		return nil, loadErr
	}
	if len(runtimeSnapshot) > 0 {
		return runtimeSnapshot, nil
	}
	stored, decodeErr := session.DecodeMCPServersSnapshot(metadata[session.MCPServersSnapshotMetadataKey])
	if decodeErr != nil {
		return nil, fmt.Errorf("decoding stored MCP snapshot: %w", decodeErr)
	}
	return session.SanitizeStoredMCPSnapshotForResume(stored), nil
}

func (s *Server) providerSessionMCPServers(providerName, identity, workDir, transport string) ([]runtime.MCPServerConfig, error) {
	cfg := s.state.Config()
	if cfg == nil || strings.TrimSpace(workDir) == "" || strings.TrimSpace(transport) != "acp" {
		return nil, nil
	}
	synthetic := &config.Agent{Provider: providerName}
	catalog, err := materialize.EffectiveMCPForSession(cfg, s.state.CityPath(), synthetic, firstNonEmptyString(identity, providerName), workDir, queryTopology(s.state))
	if err != nil {
		return nil, fmt.Errorf("loading effective MCP: %w", err)
	}
	return materialize.RuntimeMCPServers(catalog.Servers), nil
}

func (s *Server) sessionMCPServers(template, providerName, identity, workDir, transport, sessionKind string, metadata map[string]string) ([]runtime.MCPServerConfig, error) {
	cfg := s.state.Config()
	if cfg == nil || strings.TrimSpace(workDir) == "" || strings.TrimSpace(transport) != "acp" {
		return nil, nil
	}
	agentCfg, agentFound := resolveSessionTemplateAgent(cfg, template)
	if session.UseAgentTemplateForProviderResolution(sessionKind, metadata, providerName, agentCfg.Provider, agentFound) && agentFound {
		catalog, err := materialize.EffectiveMCPForSession(
			cfg,
			s.state.CityPath(),
			&agentCfg,
			firstNonEmptyString(identity, template),
			workDir,
			queryTopology(s.state),
		)
		if err != nil {
			return nil, fmt.Errorf("loading effective MCP: %w", err)
		}
		return materialize.RuntimeMCPServers(catalog.Servers), nil
	}
	return s.providerSessionMCPServers(firstNonEmptyString(providerName, template), identity, workDir, transport)
}

func (s *Server) sessionMetadata(sessionID string) map[string]string {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	bead, err := store.Get(sessionID)
	if err != nil {
		return nil
	}
	return bead.Metadata
}

func providerSessionMCPIdentity(providerName, alias string) (string, error) {
	if alias = strings.TrimSpace(alias); alias != "" {
		return alias, nil
	}
	return session.GenerateAdhocIdentity(providerName)
}

func sessionExplicitNameForCreate(agentCfg config.Agent, alias string) (string, error) {
	if !agentCfg.SupportsMultipleSessions() || strings.TrimSpace(alias) != "" {
		return "", nil
	}
	return session.GenerateAdhocExplicitName(agentCfg.Name)
}

func (s *Server) resolveSessionWorkDir(agentCfg config.Agent, qualifiedName string) (string, error) {
	cfg := s.state.Config()
	if cfg == nil {
		return "", errors.New("no city config loaded")
	}
	workDir, err := workdirutil.ResolveWorkDirPathStrict(
		s.state.CityPath(),
		workdirutil.CityName(s.state.CityPath(), cfg),
		qualifiedName,
		agentCfg,
		cfg.Rigs,
	)
	if err != nil {
		return "", err
	}
	if workDir == "" {
		workDir = s.state.CityPath()
	}
	return workDir, nil
}

// resolveSessionTemplateWithBareNameFallback resolves a session template
// by name, retrying with the qualified name when the input is a bare
// agent name that matches exactly one configured agent. Keeps the
// two-phase lookup out of the handler.
func (s *Server) resolveSessionTemplateWithBareNameFallback(name string) (*config.ResolvedProvider, string, string, string, error) {
	resolved, workDir, transport, template, err := s.resolveSessionTemplateForCreate(name)
	if err == nil {
		return resolved, workDir, transport, template, nil
	}
	if !errors.Is(err, errSessionTemplateNotFound) || strings.Contains(name, "/") {
		return nil, "", "", "", err
	}
	agentCfg, ok := findUniqueAgentTemplateByBareName(s.state.Config(), name)
	if !ok {
		return nil, "", "", "", err
	}
	return s.resolveSessionTemplateForCreate(agentCfg.QualifiedName())
}

func (s *Server) resolveSessionTemplateForCreate(template string) (*config.ResolvedProvider, string, string, string, error) {
	cfg := s.state.Config()
	if cfg == nil {
		return nil, "", "", "", errors.New("no city config loaded")
	}
	agentCfg, ok := resolveSessionTemplateAgent(cfg, template)
	if !ok {
		return nil, "", "", "", errSessionTemplateNotFound
	}
	resolved, err := config.ResolveProvider(&agentCfg, &cfg.Workspace, cfg.Providers, exec.LookPath)
	if err != nil {
		return nil, "", "", "", err
	}
	workDir, err := s.resolveSessionWorkDir(agentCfg, agentCfg.QualifiedName())
	if err != nil {
		return nil, "", "", "", err
	}
	return resolved, workDir, config.ResolveSessionCreateTransport(agentCfg.Session, resolved), agentCfg.QualifiedName(), nil
}

//nolint:unparam // kept as a focused test helper even though current call sites use one template shape.
func (s *Server) resolveSessionTemplate(template string) (*config.ResolvedProvider, string, string, string, error) {
	cfg := s.state.Config()
	if cfg == nil {
		return nil, "", "", "", errors.New("no city config loaded")
	}
	agentCfg, ok := resolveSessionTemplateAgent(cfg, template)
	if !ok {
		return nil, "", "", "", errSessionTemplateNotFound
	}
	resolved, err := config.ResolveProvider(&agentCfg, &cfg.Workspace, cfg.Providers, exec.LookPath)
	if err != nil {
		return nil, "", "", "", err
	}
	workDir, err := s.resolveSessionWorkDir(agentCfg, agentCfg.QualifiedName())
	if err != nil {
		return nil, "", "", "", err
	}
	return resolved, workDir, config.ResolveSessionCreateTransport(agentCfg.Session, resolved), agentCfg.QualifiedName(), nil
}

func (s *Server) buildSessionResume(info session.Info) (string, runtime.Config, error) {
	cmd := session.BuildResumeCommand(info)
	metadata := s.sessionMetadata(info.ID)
	resolved, workDir, transport, ambiguous, _ := s.resolveSessionRuntimeWithMetadata(info, metadata)
	if resolved == nil {
		return cmd, runtime.Config{WorkDir: info.WorkDir}, nil
	}
	if ambiguous {
		return "", runtime.Config{}, fmt.Errorf("%w: recreate the stopped session or resume it while ACP metadata can still be persisted", errAmbiguousLegacyACPTransport)
	}
	mcpServers, err := s.resumeSessionMCPServers(info, metadata, resolved, firstNonEmptyString(workDir, info.WorkDir), transport)
	if err != nil {
		return "", runtime.Config{}, err
	}
	resolvedInfo := info
	if command, err := s.resolvedSessionRuntimeCommand(resolved, transport, info.Command, metadata); err == nil {
		resolvedInfo.Command = command
	} else {
		logSessionResumeCommandFallback(info.ID)
		resolvedInfo.Command = fallbackSessionRuntimeCommand(resolved, transport, info.Command, info.Provider)
	}
	resumeCommand := resolved.ResumeCommand
	if overrides, err := session.ParseTemplateOverrides(metadata); err == nil {
		if command, err := config.BuildProviderResumeCommand(resolved, overrides); err == nil && strings.TrimSpace(command) != "" {
			resumeCommand = command
		}
	}
	resolvedInfo.Provider = resolved.Name
	resolvedInfo.Transport = transport
	resolvedInfo.ResumeFlag = resolved.ResumeFlag
	resolvedInfo.ResumeStyle = resolved.ResumeStyle
	resolvedInfo.ResumeCommand = resumeCommand
	programStatusArm, providerEnv := sessionProgramStatus(configuredProgramStatusMode(s.state.Config()), resolved, transport)
	sessionEnv := cityAnchoredSessionEnv(s.state.CityPath(), configuredWorkspaceSessionEnv(s.state.Config()), providerEnv)
	return session.BuildResumeCommand(resolvedInfo), withOperatorEnv(sessionResumeHints(resolved, workDir, sessionEnv, mcpServers, sessionResumeInteractive(metadata), programStatusArm), configuredWorkspaceSessionEnv(s.state.Config()), resolved), nil
}

// logSessionResumeCommandFallback warns that a resume resolver could not build
// the provider launch command and selected its fallback command. It takes only
// the session ID: the resolution error can embed submitted option keys and
// values, and commands and environment can carry private data, so none of them
// reach the log. The resume resolvers call it from their fallback branches;
// the ACP transport probe, which compares candidate commands without selecting
// one, stays quiet.
func logSessionResumeCommandFallback(sessionID string) {
	log.Printf("gc api: warning: session %q: provider launch command resolution failed; using fallback launch command", sessionID)
}

func (s *Server) resolvedSessionRuntimeCommand(resolved *config.ResolvedProvider, transport, storedCommand string, metadata map[string]string) (string, error) {
	configuredCommand := configuredSessionRuntimeCommand(resolved, transport)
	if configuredCommand == "" {
		if command := strings.TrimSpace(storedCommand); command != "" {
			return command, nil
		}
		return "", fmt.Errorf("resolved provider %q has no launch command", resolved.Name)
	}
	optionOverrides, err := session.ParseTemplateOverrides(metadata)
	if err != nil {
		return "", fmt.Errorf("parsing template overrides: %w", err)
	}
	launchCommand, err := config.BuildProviderLaunchCommand(s.state.CityPath(), resolved, optionOverrides, transport)
	if err != nil {
		return "", fmt.Errorf("building provider launch command: %w", err)
	}
	desiredCommand := firstNonEmptyString(launchCommand.Command, configuredCommand, resolved.Name)
	if command := strings.TrimSpace(storedCommand); shouldPreserveStoredRuntimeCommandForTransport(command, desiredCommand, transport, optionOverrides) {
		return command, nil
	}
	return desiredCommand, nil
}

func configuredSessionRuntimeCommand(resolved *config.ResolvedProvider, transport string) string {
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

func fallbackSessionRuntimeCommand(resolved *config.ResolvedProvider, transport, storedCommand, fallbackProvider string) string {
	resolvedCommand := configuredSessionRuntimeCommand(resolved, transport)
	return firstNonEmptyString(storedCommand, resolvedCommand, fallbackProvider, resolved.Name)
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

func (s *Server) resolveWorkerSessionRuntime(info session.Info) (*worker.ResolvedRuntime, error) {
	return s.resolveWorkerSessionRuntimeWithMetadata(info, "", nil)
}

func (s *Server) resolveWorkerSessionRuntimeWithMetadata(info session.Info, _ string, metadata map[string]string) (*worker.ResolvedRuntime, error) {
	if metadata == nil {
		metadata = s.sessionMetadata(info.ID)
	}
	resolved, workDir, transport, ambiguous, agent := s.resolveSessionRuntimeWithMetadata(info, metadata)
	launch, workRefusal := session.WithWorkPermissions(resolved, metadata)
	if resolved == nil {
		return worker.RefusedRuntime(info, cmp.Or(agent.StartRefusal(nil, info, "", ""), workRefusal)), nil
	}
	if ambiguous {
		return nil, fmt.Errorf("%w: recreate the stopped session or resume it while ACP metadata can still be persisted", errAmbiguousLegacyACPTransport)
	}
	mcpServers, err := s.resumeSessionMCPServers(info, metadata, resolved, firstNonEmptyString(workDir, info.WorkDir), transport)
	if err != nil {
		return nil, err
	}
	command, err := s.resolvedSessionRuntimeCommand(resolved, transport, info.Command, launch)
	if err != nil {
		logSessionResumeCommandFallback(info.ID)
		command = fallbackSessionRuntimeCommand(resolved, transport, info.Command, info.Provider)
	}
	command, startRefusal := session.PermittedCommand(s.state.CityPath(), resolved, transport, command, launch)
	resumeCommand := firstNonEmptyString(resolved.ResumeCommand, session.PermittedResumeCommand(resolved, command, info))
	if overrides, err := session.ParseTemplateOverrides(launch); err == nil {
		if command, err := config.BuildProviderResumeCommand(resolved, overrides); err == nil && strings.TrimSpace(command) != "" {
			resumeCommand = command
		}
	}
	startRefusal = cmp.Or(startRefusal, workRefusal, agent.StartRefusal(resolved, info, command, resumeCommand))
	programStatusArm, providerEnv := sessionProgramStatus(configuredProgramStatusMode(s.state.Config()), resolved, transport)
	sessionEnv := cityAnchoredSessionEnv(s.state.CityPath(), configuredWorkspaceSessionEnv(s.state.Config()), providerEnv)
	// This resolver builds the launch hints for every API resume, so the startup
	// prompt must be delivered through them: without a payload and the delivered
	// marker, the SessionStart hook is the only carrier and the provider
	// truncates a large prompt (ga-4k4zfk).
	hints, err := s.state.ApplyStartupPrompt(info, resolved, transport,
		withOperatorEnv(sessionResumeHints(resolved, firstNonEmptyString(workDir, info.WorkDir), sessionEnv, mcpServers, sessionResumeInteractive(metadata), programStatusArm), configuredWorkspaceSessionEnv(s.state.Config()), resolved))
	if err != nil {
		return nil, err
	}
	launchOverrides, _ := session.ParseTemplateOverrides(launch) // startRefusal has the error
	hints.PermissionRestriction = resolved.WrittenRestriction(launchOverrides)
	runtimeCfg, err := worker.NormalizeResolvedRuntime(worker.ResolvedRuntime{
		Command:    command,
		WorkDir:    firstNonEmptyString(info.WorkDir, workDir),
		Provider:   firstNonEmptyString(info.Provider, resolved.Name),
		SessionEnv: sessionEnv,
		Hints:      hints,
		Resume: session.ProviderResume{
			ResumeFlag:    firstNonEmptyString(resolved.ResumeFlag, info.ResumeFlag),
			ResumeStyle:   firstNonEmptyString(resolved.ResumeStyle, info.ResumeStyle),
			ResumeCommand: resumeCommand,
			SessionIDFlag: resolved.SessionIDFlag,
		},
		StartRefusal: startRefusal,
	})
	if err != nil {
		return nil, err
	}
	return &runtimeCfg, nil
}

func storedSessionProvesACPTransport(resolved *config.ResolvedProvider, configuredTransport, storedCommand string, metadata map[string]string) bool {
	if metadata != nil {
		if strings.TrimSpace(metadata[session.MCPIdentityMetadataKey]) != "" ||
			strings.TrimSpace(metadata[session.MCPServersSnapshotMetadataKey]) != "" {
			return true
		}
		if strings.TrimSpace(configuredTransport) == "acp" && legacyResumeMetadataProvesACPTransport(metadata) {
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

func legacyResumeMetadataProvesACPTransport(metadata map[string]string) bool {
	if metadata == nil {
		return false
	}
	return strings.TrimSpace(metadata["resume_command"]) != "" ||
		strings.TrimSpace(metadata["resume_flag"]) != "" ||
		strings.TrimSpace(metadata["session_key"]) != ""
}

func legacyACPTransportAmbiguous(resolved *config.ResolvedProvider, configuredTransport, storedCommand string, metadata map[string]string) bool {
	if strings.TrimSpace(configuredTransport) != "acp" || resolved == nil {
		return false
	}
	if storedSessionProvesACPTransport(resolved, configuredTransport, storedCommand, metadata) {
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

func (s *Server) startedConfigHashProvesACPTransport(
	info session.Info,
	metadata map[string]string,
	resolved *config.ResolvedProvider,
	workDir,
	configuredTransport,
	sessionKind string,
) bool {
	if strings.TrimSpace(configuredTransport) != "acp" || resolved == nil || metadata == nil {
		return false
	}
	startedHash := strings.TrimSpace(metadata["started_config_hash"])
	if startedHash == "" {
		return false
	}
	acpCommand, err := s.resolvedSessionRuntimeCommand(resolved, "acp", info.Command, metadata)
	if err != nil {
		acpCommand = fallbackSessionRuntimeCommand(resolved, "acp", info.Command, info.Provider)
	}
	defaultCommand, err := s.resolvedSessionRuntimeCommand(resolved, "", info.Command, metadata)
	if err != nil {
		defaultCommand = fallbackSessionRuntimeCommand(resolved, "", info.Command, info.Provider)
	}
	mcpServers, err := s.sessionMCPServers(
		info.Template,
		firstNonEmptyString(info.Provider, resolved.Name),
		resumeSessionIdentity(info, metadata),
		firstNonEmptyString(workDir, info.WorkDir),
		"acp",
		sessionKind,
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

func resolvedSessionTransport(info session.Info, resolved *config.ResolvedProvider, configuredTransport string, metadata map[string]string, allowConfiguredTransportFallback bool) string {
	if transport := strings.TrimSpace(info.Transport); transport != "" {
		return transport
	}
	if strings.TrimSpace(info.Provider) == "acp" {
		return "acp"
	}
	if storedSessionProvesACPTransport(resolved, configuredTransport, info.Command, metadata) {
		return "acp"
	}
	if strings.TrimSpace(info.Command) == "" {
		return strings.TrimSpace(configuredTransport)
	}
	if allowConfiguredTransportFallback {
		return strings.TrimSpace(configuredTransport)
	}
	return ""
}

func (s *Server) resolveSessionRuntimeWithMetadata(info session.Info, metadata map[string]string) (*config.ResolvedProvider, string, string, bool, session.MissingAgent) {
	cfg := s.state.Config()
	var (
		resolved            *config.ResolvedProvider
		workDir             string
		configuredTransport string
		agent               session.MissingAgent
	)
	if cfg != nil {
		agentCfg, agentFound := resolveSessionTemplateAgent(cfg, info.Template)
		sessionKind := legacySessionKind(metadata)
		if session.UseAgentTemplateForProviderResolution(sessionKind, metadata, info.Provider, agentCfg.Provider, true) {
			agent.Gone = !agentFound
			if agentFound {
				candidate, err := config.ResolveProvider(&agentCfg, &cfg.Workspace, cfg.Providers, exec.LookPath)
				agent.Err = err
				if err == nil {
					candidateWorkDir, workDirErr := s.resolveSessionWorkDir(agentCfg, agentCfg.QualifiedName())
					agent.Err = workDirErr
					if workDirErr == nil {
						resolved = candidate
						workDir = candidateWorkDir
						if info.WorkDir != "" {
							workDir = info.WorkDir
						}
						configuredTransport = config.ResolveSessionCreateTransport(agentCfg.Session, resolved)
					}
				}
			}
		}
	}
	if resolved == nil {
		providerName := strings.TrimSpace(info.Provider)
		if providerName == "" {
			providerName = info.Template
		}
		candidate, err := s.resolveBareProvider(providerName)
		if err != nil {
			return nil, "", "", false, agent
		}
		resolved = candidate
		workDir = info.WorkDir
		if workDir == "" {
			workDir = s.state.CityPath()
		}
		configuredTransport = resolved.ProviderSessionCreateTransport()
	}
	transport := resolvedSessionTransport(info, resolved, configuredTransport, metadata, false)
	if transport == "" && s.startedConfigHashProvesACPTransport(info, metadata, resolved, workDir, configuredTransport, legacySessionKind(metadata)) {
		transport = "acp"
	}
	return resolved, workDir, transport, transport == "" && legacyACPTransportAmbiguous(resolved, configuredTransport, info.Command, metadata), agent
}

// resolveBareProvider resolves a provider by name without an agent template.
func (s *Server) resolveBareProvider(providerName string) (*config.ResolvedProvider, error) {
	cfg := s.state.Config()
	if cfg == nil {
		return nil, errors.New("no city config loaded")
	}
	return config.ResolveProvider(
		&config.Agent{Provider: providerName},
		&cfg.Workspace,
		cfg.Providers,
		exec.LookPath,
	)
}
