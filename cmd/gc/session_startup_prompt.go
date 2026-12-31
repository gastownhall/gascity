package main

import (
	"io"
	"maps"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// startupPromptCity delivers startup prompts to launches of one city's sessions
// that gc starts outside the reconciler: the CLI and API worker-factory resume
// resolvers (ga-4k4zfk). The reconciler renders and delivers its own prompt.
type startupPromptCity struct {
	path   string
	cfg    *config.City
	stderr io.Writer
}

// applyTo returns hints with the startup prompt of the session described by
// info delivered for a launch that resumes it. resolved and transport are the
// provider and transport the caller resolved for this launch. The prompt rides
// the post-start nudge and the launch env carries GC_STARTUP_PROMPT_DELIVERED,
// so the SessionStart hook adds context without repeating a prompt it cannot
// inline past the provider's size cap. When the provider hook supplies the role
// to every generation instead (startupPromptSource.roleSuppliedByHook), the
// resume sends no turn: these resolvers carry no configured nudge, and the next
// human message, submit or queued nudge starts the turn. The CLI resolver
// restages the provider overlay first (applyWorkerOverlayHints); the API
// resolver does not, so an API resume relies on the plugin a previous launch
// staged in the session workdir. It applies the reconciler's promptDelivery
// policy and returns hints unchanged when nothing can or needs to be delivered:
// a closed session, a session with no agent config or prompt, a client's provider
// chat (isClientProviderChat), and a runtime that
// cannot be confirmed to carry a nudge (subprocess ignores cfg.Nudge, so marking
// the launch delivered would suppress the hook and lose the prompt).
//
// Running sessions are NOT skipped. The worker factory resolves these hints once
// per handle, and an interrupting submit stops a running session and relaunches
// it with the same hints (Manager.interruptAndSubmitLocked), so the payload must
// already be there when a handle is built over a live runtime.
func (c startupPromptCity) applyTo(info session.Info, resolved *config.ResolvedProvider, transport string, hints runtime.Config) (runtime.Config, error) {
	if info.Closed {
		return hints, nil
	}
	agent := findAgentByTemplate(c.cfg, info.Template)
	if agent == nil {
		return hints, nil
	}
	// A client's provider chat gets no worker persona on any start path: the
	// hook (primeHookClientChat) and the reconciler send it the beacon alone.
	if isClientProviderChat(agent, info.SessionOrigin, info.Alias) {
		return hints, nil
	}
	runtimeName := effectiveSessionProvider(agent.Session, c.cfg.Session.Provider)
	if transport != config.SessionTransportACP && promptDeliverySupportFor(runtimeName, c.cfg.Runtimes) == promptDeliverySupportUnsupported {
		return hints, nil
	}
	prompt := c.promptFor(agent, info)
	if prompt == "" {
		return hints, nil
	}
	providerName := ""
	if resolved != nil {
		providerName = resolved.Name
	}
	plan, err := planStartupPrompt(startupPromptSource{
		TemplateName: agent.QualifiedName(),
		SessionName:  info.SessionName,
		InstanceName: info.AgentName,
		Prompt:       prompt,
		IsACP:        transport == config.SessionTransportACP,
		// The reconciler reads this from the resolved template; these
		// resolvers never resolve one, so they ask the same question here.
		HookEnabled:      config.AgentHasHooks(agent, &c.cfg.Workspace, providerName, c.cfg.Providers),
		ResolvedProvider: resolved,
		HintNudge:        hints.Nudge,
		RuntimeName:      runtimeName,
		CityRuntimes:     c.cfg.Runtimes,
	}, startupPromptResumeLaunch)
	if err != nil {
		return runtime.Config{}, err
	}
	// hints.Env can alias the caller's session env; the marker belongs to this
	// launch only.
	hints.Env = maps.Clone(hints.Env)
	plan.applyTo(&hints)
	return hints, nil
}

// promptFor renders the prompt gc prime would emit for agent a in the session
// described by info, or "" when there is nothing to deliver. The template
// context is built from the session's own identity, never from the calling
// process's GC_* environment: a CLI or API resolver runs in an operator's shell
// or the controller, so ambient identity would render another agent's prompt.
// The result is gc prime's rendering, which the hook would otherwise carry: it
// has no beacon (the hook still emits one) and no assigned-skills appendix, and
// it uses the controller-safe query topology the reconciler renders with
// (cityQueryTopology reopens the storage binding, which a controller must not do).
func (c startupPromptCity) promptFor(a *config.Agent, info session.Info) string {
	promptTemplate := startupPromptTemplate(c.cfg, a)
	if promptTemplate == "" || suppressStartupPromptForAgent(a) {
		return ""
	}
	identity := primeSessionIdentity{
		Alias: info.Alias,
		Agent: firstNonEmptyGCString(info.AgentName, a.QualifiedName()),
		Dir:   info.WorkDir,
	}
	cityName := loadedCityName(c.cfg, c.path)
	ctx := buildPrimeContextWithIdentity(c.path, cityName, a, c.cfg.Rigs,
		config.QueryTopology{Beads: c.cfg.Beads}, identity, c.stderr)
	ctx.ProviderKey, ctx.ProviderDisplayName = providerInfoForAgent(a, &c.cfg.Workspace, c.cfg.Providers)
	ctx.InstructionsFile = instructionsFileForAgent(a, &c.cfg.Workspace, c.cfg.Providers)
	// Render a view of the agent that carries the template: an implicit
	// agent's own PromptTemplate is empty.
	withTemplate := *a
	withTemplate.PromptTemplate = promptTemplate
	return renderPrimeAgentPrompt(c.path, cityName, c.cfg, &withTemplate, ctx, c.stderr).Text
}
