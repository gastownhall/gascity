package worker

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// SessionEnvFinalizer completes a session environment for a runtime start. It
// receives a copy of the environment a handle would launch with and returns
// the environment to launch with instead.
type SessionEnvFinalizer func(env map[string]string) (map[string]string, error)

// ResolvedRuntime captures worker-owned launch inputs after a caller has
// resolved provider-specific runtime configuration.
type ResolvedRuntime struct {
	Command    string
	WorkDir    string
	Provider   string
	SessionEnv map[string]string
	Resume     sessionpkg.ProviderResume
	Hints      runtime.Config
	// FinalizeStartEnv, when set, completes the environment only for handle
	// operations that can start or resume the runtime (Start, Attach, Message,
	// interrupt restarts and waking deliveries). Building a handle, observing
	// it, killing it and live-only deliveries never call it, so neither its
	// cost nor its error reaches them. Nil launches with SessionEnv as is.
	FinalizeStartEnv SessionEnvFinalizer
	// StartRefusal is why an existing session must not be started or resumed,
	// nil when it may be. A live one still takes input, and every session can be
	// read, stopped and closed.
	StartRefusal error
}

// RefusedRuntime is the runtime of an existing session that no provider resolves
// for and that must not be started because of refusal: what the session stored,
// for a handle that reaches a live one. Nil when nothing refuses.
func RefusedRuntime(info sessionpkg.Info, refusal error) *ResolvedRuntime {
	if refusal == nil {
		return nil
	}
	return &ResolvedRuntime{
		Command:  cmp.Or(info.Command, info.Provider, info.Template),
		WorkDir:  info.WorkDir,
		Provider: cmp.Or(info.Provider, info.Template),
		Resume: sessionpkg.ProviderResume{
			ResumeFlag:    info.ResumeFlag,
			ResumeStyle:   info.ResumeStyle,
			ResumeCommand: info.ResumeCommand,
		},
		StartRefusal: refusal,
	}
}

// ResolvedSessionConfig describes a new session-backed worker handle whose
// runtime inputs have already been resolved by the caller.
type ResolvedSessionConfig struct {
	Alias        string
	ExplicitName string
	Template     string
	Title        string
	Transport    string
	Metadata     map[string]string
	Runtime      ResolvedRuntime
}

func normalizeResolvedRuntimeInput(input ResolvedRuntime) ResolvedRuntime {
	input.Command = strings.TrimSpace(input.Command)
	input.WorkDir = strings.TrimSpace(input.WorkDir)
	input.Provider = strings.TrimSpace(input.Provider)
	input.SessionEnv = cloneStringMap(input.SessionEnv)
	input.Hints = cloneRuntimeConfig(input.Hints)
	if input.WorkDir == "" {
		input.WorkDir = strings.TrimSpace(input.Hints.WorkDir)
	}
	if strings.TrimSpace(input.Hints.WorkDir) == "" {
		input.Hints.WorkDir = input.WorkDir
	}
	if input.Provider == "" && input.Command != "" {
		input.Provider = input.Command
		if idx := strings.IndexAny(input.Provider, " \t"); idx >= 0 {
			input.Provider = input.Provider[:idx]
		}
	}
	return input
}

// NormalizeResolvedRuntime trims, clones, and fills derived runtime fields
// used by session-backed worker construction.
func NormalizeResolvedRuntime(input ResolvedRuntime) (ResolvedRuntime, error) {
	input = normalizeResolvedRuntimeInput(input)
	if input.Command == "" {
		return ResolvedRuntime{}, fmt.Errorf("%w: command is required", ErrHandleConfig)
	}
	if input.Provider == "" {
		return ResolvedRuntime{}, fmt.Errorf("%w: provider is required", ErrHandleConfig)
	}
	return input, nil
}

// NormalizeResolvedSessionConfig trims, clones, and validates caller-resolved
// session creation inputs before they are translated into a worker SessionSpec.
func NormalizeResolvedSessionConfig(cfg ResolvedSessionConfig) (ResolvedSessionConfig, error) {
	runtime, err := NormalizeResolvedRuntime(cfg.Runtime)
	if err != nil {
		return ResolvedSessionConfig{}, err
	}
	cfg.Transport = strings.TrimSpace(cfg.Transport)
	cfg.Metadata = cloneStringMap(cfg.Metadata)
	cfg.Runtime = runtime
	return cfg, nil
}

// SessionSpecForResolvedRuntime translates resolved runtime inputs into the
// canonical worker session spec used by session-backed handles.
func SessionSpecForResolvedRuntime(cfg ResolvedSessionConfig) (SessionSpec, error) {
	cfg, err := NormalizeResolvedSessionConfig(cfg)
	if err != nil {
		return SessionSpec{}, err
	}

	return SessionSpec{
		Alias:        cfg.Alias,
		ExplicitName: cfg.ExplicitName,
		Template:     cfg.Template,
		Title:        cfg.Title,
		Command:      cfg.Runtime.Command,
		WorkDir:      cfg.Runtime.WorkDir,
		Provider:     cfg.Runtime.Provider,
		Transport:    cfg.Transport,
		Env:          cfg.Runtime.SessionEnv,
		Resume:       cfg.Runtime.Resume,
		Hints:        cfg.Runtime.Hints,
		Metadata:     cfg.Metadata,

		FinalizeStartEnv: cfg.Runtime.FinalizeStartEnv,
		StartRefusal:     cfg.Runtime.StartRefusal,
	}, nil
}

func applyResolvedRuntimeToSessionSpec(spec *SessionSpec, runtime *ResolvedRuntime) {
	if spec == nil || runtime == nil {
		return
	}
	normalized := normalizeResolvedRuntimeInput(*runtime)

	if command := normalized.Command; command != "" {
		spec.Command = command
	}
	if provider := normalized.Provider; provider != "" {
		spec.Provider = provider
	}
	if workDir := normalized.WorkDir; workDir != "" {
		spec.WorkDir = workDir
	}

	spec.Env = normalized.SessionEnv
	spec.Resume = normalized.Resume
	spec.Hints = normalized.Hints
	spec.FinalizeStartEnv = normalized.FinalizeStartEnv
	spec.StartRefusal = normalized.StartRefusal
	if strings.TrimSpace(spec.Hints.WorkDir) == "" {
		spec.Hints.WorkDir = strings.TrimSpace(spec.WorkDir)
	}
}

// SessionForResolvedRuntime constructs a session-backed handle from caller-
// resolved runtime inputs without forcing the caller to rebuild SessionSpec.
func (f *Factory) SessionForResolvedRuntime(cfg ResolvedSessionConfig) (Handle, error) {
	spec, err := SessionSpecForResolvedRuntime(cfg)
	if err != nil {
		return nil, err
	}
	return f.Session(spec)
}
