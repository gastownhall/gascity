package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// startupPromptLaunch is the kind of launch a startup prompt is delivered to.
type startupPromptLaunch int

const (
	// startupPromptFreshLaunch begins a conversation: promptDelivery routes the
	// prompt through the argv suffix, the argv flag or the nudge, by provider
	// prompt mode and prompt size.
	startupPromptFreshLaunch startupPromptLaunch = iota
	// startupPromptResumeLaunch continues a conversation that already has
	// history. The prompt is re-delivered as the post-start nudge and never
	// through argv: an argv prompt behind a resume command would be submitted to
	// the continued conversation as a new turn.
	startupPromptResumeLaunch
)

// startupPromptSource is what a launch builder knows about the prompt it must
// deliver. TemplateParams projects onto it for the reconciler; the worker
// resolvers build it from the session and its agent.
type startupPromptSource struct {
	TemplateName string
	SessionName  string
	InstanceName string
	Prompt       string
	// Beacon is the bare identity line (`[city] agent • ts`, no prime
	// instruction) that opens a resume turn when the provider hook supplies
	// the role (roleSuppliedByHook), and is the whole turn when no nudge is
	// configured. The worker resolvers leave it empty, and that is what makes
	// a worker-factory resume send no turn: they carry no configured nudge
	// either. Were they to carry one, it would go out without a beacon.
	Beacon string
	IsACP  bool
	// HookEnabled is config.AgentHasHooks for the launching agent: its
	// provider hooks are installed.
	HookEnabled bool
	// ClientProviderChat marks a client's provider chat (isClientProviderChat),
	// whose hook emits no persona.
	ClientProviderChat bool
	ResolvedProvider   *config.ResolvedProvider
	HintNudge          string
	RuntimeName        string
	CityRuntimes       map[string]config.DiscoveredRuntime
}

// roleSuppliedByHook reports whether the provider hook supplies the rendered
// role prompt to every model generation of this launch, so a resume does not
// replay it as a user turn. The hook decorates generations but never starts
// one; resumeNudge decides what, if anything, starts the turn.
//
// Every condition must hold. The resolved provider's builtin family stages a
// per-turn role hook (config.ResolvedProvider.HookSuppliesRolePerTurn);
// providers whose hooks prime once at SessionStart (pi, codex, antigravity,
// claude via settings) are excluded by that family fact, not by
// SupportsHooks, which is true for them as well. The hook is installed for
// this agent (HookEnabled: true by default for opencode/mimocode, whose
// overlay is staged for every launch; an explicit hooks_installed = false
// means no plugin, so the nudge stays the only carrier). The session is not
// ACP, whose transport never loads the CLI plugin. And the session is not a
// client's provider chat: its hook writes no persona (primeHookClientChat),
// so it keeps its beacon-only turns.
func (s startupPromptSource) roleSuppliedByHook() bool {
	return s.HookEnabled && !s.IsACP && !s.ClientProviderChat && s.ResolvedProvider.HookSuppliesRolePerTurn()
}

// resumeNudge is the restart turn delivered to a resumed provider
// conversation. The rendered prompt rides along so a restarted session does
// not land idle, unless the provider hook re-supplies it to every generation:
// replaying it there would persist another copy of the role as a user message
// on every wake.
//
// On that hook-primed branch the turn is the beacon followed by the configured
// nudge: the nudge is the reason for the turn, and the beacon identifies the
// wake. With no configured nudge the turn is the beacon alone: the hook supplies
// the role but never starts a generation, and the claim backstops cover pool
// seats only, so a named session holding work would otherwise land idle. A
// source with no Beacon (the worker resolvers) or with a suppressed startup
// prompt sends no turn: tmux and herdr skip an empty nudge.
func (s startupPromptSource) resumeNudge() string {
	if s.roleSuppliedByHook() {
		if strings.TrimSpace(s.HintNudge) == "" {
			if strings.TrimSpace(s.Prompt) == "" {
				// Startup prompt suppressed (deterministic control dispatcher).
				return ""
			}
			return s.Beacon
		}
		return restartPromptNudge(s.Beacon, s.HintNudge)
	}
	return restartPromptNudge(s.Prompt, s.HintNudge)
}

// configuredMode names the prompt-delivery mode the source's provider is
// configured for, for the oversized-prompt log record.
func (s startupPromptSource) configuredMode() string {
	switch {
	case s.IsACP:
		return "acp"
	case s.ResolvedProvider != nil && s.ResolvedProvider.PromptMode != "":
		return s.ResolvedProvider.PromptMode
	}
	return "arg"
}

// startupPromptPlan is how one launch carries its startup prompt. applyTo is the
// only writer of the launch payload and the delivered marker, so a launch cannot
// carry one without the other: a non-empty prompt with no payload and no marker
// would leave the SessionStart hook as the sole, size-limited carrier
// (ga-4k4zfk).
type startupPromptPlan struct {
	PromptSuffix string
	PromptFlag   string
	Nudge        string
	// MarkDelivered reports whether the launch sets GC_STARTUP_PROMPT_DELIVERED,
	// which tells the SessionStart hook to add context without repeating the
	// prompt. Like promptDeliveryResult.Delivered it means delivery was selected
	// for this launch, not that the agent consumed the prompt.
	MarkDelivered bool
	// Delivery is promptDelivery's pure routing decision. The reconciler stamps
	// its priming markers from it, never from the env marker, which a resume
	// launch sets for hook consumption even though it delivers nothing new.
	Delivery promptDeliveryResult
	launch   startupPromptLaunch
}

// planStartupPrompt decides how a launch of the given kind carries src's prompt.
// Every launch runs promptDelivery first, so the oversized-prompt policy
// (fallback to the nudge, or a hard failure on a runtime with no fallback,
// ga-q8wgom.1.1) is identical for every launch builder.
func planStartupPrompt(src startupPromptSource, launch startupPromptLaunch) (startupPromptPlan, error) {
	delivery, err := promptDelivery(src.Prompt, src.IsACP, src.ResolvedProvider, src.HintNudge, src.RuntimeName, src.CityRuntimes)
	if err != nil {
		logOversizedPromptDelivery(slog.Default().Error,
			"startup prompt exceeds argv-safety threshold; no fallback delivery available",
			src, "hard-fail")
		return startupPromptPlan{}, fmt.Errorf("template %q (session %q): %w", src.TemplateName, src.SessionName, err)
	}
	if delivery.OversizedFallback {
		logOversizedPromptDelivery(slog.Default().Warn,
			"startup prompt exceeds argv-safety threshold; falling back to nudge delivery",
			src, "nudge-fallback")
	}
	if launch == startupPromptResumeLaunch {
		plan := resumeStartupPromptPlan(src)
		plan.Delivery = delivery
		return plan, nil
	}
	return startupPromptPlan{
		PromptSuffix:  delivery.PromptSuffix,
		PromptFlag:    delivery.PromptFlag,
		Nudge:         delivery.Nudge,
		MarkDelivered: delivery.Delivered,
		Delivery:      delivery,
		launch:        launch,
	}, nil
}

// resumeStartupPromptPlan is the plan for a launch that continues a conversation:
// the restart turn (src.resumeNudge) rides the nudge and the marker is set
// whenever there is a prompt. A session whose hook supplies the role is still
// primed, through the hook rather than the nudge, so the marker is set for it
// too.
func resumeStartupPromptPlan(src startupPromptSource) startupPromptPlan {
	return startupPromptPlan{
		Nudge:         src.resumeNudge(),
		MarkDelivered: strings.TrimSpace(src.Prompt) != "",
		launch:        startupPromptResumeLaunch,
	}
}

// applyTo writes the plan's payload and marker into cfg. cfg.Env must be owned
// by the caller: it is written in place, and allocated when the plan marks a
// launch that has no env. A resume launch also strips a stale marker, so a
// resume that delivers nothing never inherits one.
func (p startupPromptPlan) applyTo(cfg *runtime.Config) {
	cfg.PromptSuffix = p.PromptSuffix
	cfg.PromptFlag = p.PromptFlag
	cfg.Nudge = p.Nudge
	if p.launch == startupPromptResumeLaunch {
		delete(cfg.Env, startupPromptDeliveredEnv)
	}
	if p.MarkDelivered {
		if cfg.Env == nil {
			cfg.Env = map[string]string{}
		}
		cfg.Env[startupPromptDeliveredEnv] = "1"
	}
}

// startupPromptSource projects the reconciler's resolved template onto the
// inputs of the shared delivery decision.
func (tp TemplateParams) startupPromptSource() startupPromptSource {
	return startupPromptSource{
		TemplateName:       tp.TemplateName,
		SessionName:        tp.SessionName,
		InstanceName:       tp.InstanceName,
		Prompt:             tp.Prompt,
		Beacon:             tp.Beacon,
		IsACP:              tp.IsACP,
		HookEnabled:        tp.HookEnabled,
		ClientProviderChat: tp.ClientProviderChat,
		ResolvedProvider:   tp.ResolvedProvider,
		HintNudge:          tp.Hints.Nudge,
		RuntimeName:        tp.EffectiveSessionProvider,
		CityRuntimes:       tp.CityRuntimes,
	}
}
