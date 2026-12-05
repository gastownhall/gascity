package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionacp "github.com/gastownhall/gascity/internal/runtime/acp"
	sessionexec "github.com/gastownhall/gascity/internal/runtime/exec"
	sessionherdr "github.com/gastownhall/gascity/internal/runtime/herdr"
	"github.com/gastownhall/gascity/internal/runtime/registry"
	sessionssh "github.com/gastownhall/gascity/internal/runtime/ssh"
	sessionsubprocess "github.com/gastownhall/gascity/internal/runtime/subprocess"
	sessiont3bridge "github.com/gastownhall/gascity/internal/runtime/t3bridge"
	sessiontmux "github.com/gastownhall/gascity/internal/runtime/tmux"
)

// runtimeRegistry resolves session provider selection names. Builtins
// register below; pack-declared runtimes register per city via
// runtimeRegistryForCity — this registry itself is never mutated after
// construction. The behavior contract for selection lives in
// internal/runtime/REQUIREMENTS.md (RUNTIME-SEL rows).
var runtimeRegistry = buildRuntimeRegistry()

// buildRuntimeRegistry registers the builtin runtime providers. Each
// registration mirrors one arm of the pre-registry selection switch;
// constructor helpers (providerStateDir, tmuxConfigFromSession,
// newHybridProvider) stay in providers.go.
func buildRuntimeRegistry() *registry.Registry {
	r := registry.New()
	// Registration failures here are programmer errors (duplicate or
	// blank builtin names) caught by cmd/gc tests; they cannot occur at
	// runtime from configuration input.
	must := func(err error) {
		if err != nil {
			panic("building runtime registry: " + err.Error())
		}
	}
	// Host capabilities each runtime guarantees (runtime.HostCapabilities).
	// They key skill/MCP materialization (canStage1Materialize,
	// isStage2EligibleSession): a runtime passes those gates by declaring
	// what it guarantees here, never by being named there.
	hostFilesystem := registry.WithHostCapabilities(registry.StaticHostCapabilities(runtime.HostCapabilities{
		SharesHostFilesystem: true,
	}))
	hostFilesystemAndPreStart := registry.WithHostCapabilities(registry.StaticHostCapabilities(runtime.HostCapabilities{
		SharesHostFilesystem: true,
		RunsHostPreStart:     true,
	}))

	must(r.Register("fake", func(_ string, _ config.SessionConfig, _, _ string) (runtime.Provider, error) {
		return runtime.NewFake(), nil
	}))
	must(r.Register("fail", func(_ string, _ config.SessionConfig, _, _ string) (runtime.Provider, error) {
		return runtime.NewFailFake(), nil
	}))
	// subprocess children read the host filesystem, but the runtime stages
	// CopyFiles and overlays without executing cfg.PreStart.
	must(r.Register("subprocess", func(_ string, _ config.SessionConfig, _, cityPath string) (runtime.Provider, error) {
		// Cut-over: the subprocess provider is served through the de-conflated
		// seams (runtime.NewProviderFromSeams), validated by the full Provider
		// conformance suite in TestSubprocessSeamConformance.
		if cityPath != "" {
			return sessionsubprocess.NewSeamBackedWithDir(providerStateDir("subprocess", cityPath)), nil
		}
		return sessionsubprocess.NewSeamBacked(), nil
	}, hostFilesystem))
	must(r.Register("acp", func(_ string, sc config.SessionConfig, _, cityPath string) (runtime.Provider, error) {
		cfg := acpProviderConfig(sc.ACP)
		if cityPath != "" {
			// Capture transcripts are city-rooted so they survive a
			// supervisor restart; a city-less provider captures nothing.
			cfg.TranscriptRoot = citylayout.ACPTranscriptsDir(cityPath)
			return sessionacp.NewSeamBackedWithDir(providerStateDir("acp", cityPath), cfg), nil
		}
		return sessionacp.NewSeamBacked(cfg), nil
	}))
	must(r.Register("t3bridge", func(_ string, _ config.SessionConfig, _, _ string) (runtime.Provider, error) {
		return sessiont3bridge.NewSeamBacked(), nil
	}))
	// "cloudflare" is no longer a builtin: it ships as the runtime-cloudflare
	// pack ([runtimes.cloudflare] → gc-runtime-cloudflare, RPP v0) and
	// resolves per city via runtimeRegistryForCity. A city without that pack
	// that selects session = "cloudflare" falls through to the tmux fallback
	// (RUNTIME-SEL-006) — the delivery-independence boundary (RUNTIME-PLAN-004).
	must(r.Register("k8s", func(_ string, sc config.SessionConfig, cityName, _ string) (runtime.Provider, error) {
		return k8sProviderFromSession(sc.K8s, cityName)
	}))
	// herdr (https://herdr.dev): opt-in multiplexer backend. One shared herdr
	// session-server per city; one workspace per rig/town, one tab per agent.
	// tmux stays the default; select "herdr" per-agent/city to pilot it. See
	// internal/runtime/herdr-provider-design.md. Agents run on the host, and
	// runPreStart executes cfg.PreStart there before the agent is created.
	must(r.Register("herdr", func(_ string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		session, err := herdrSessionName(cityName)
		if err != nil {
			return nil, err
		}
		return sessionherdr.New(session, providerStateDir("herdr", cityPath), cityPath, sc.SetupTimeoutDuration(), sc.SetupMaxTimeoutDuration()), nil
	}, hostFilesystemAndPreStart))
	must(r.Register("hybrid", func(_ string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		return newHybridProvider(sc, cityName, cityPath)
	}))
	must(r.RegisterPrefix("exec:", func(name string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		script := strings.TrimPrefix(name, "exec:")
		if isLegacyT3BridgeExecScript(script) {
			return sessiont3bridge.NewSeamBacked(), nil
		}
		return sessionexec.NewSeamBackedForCity(script, cityName, cityPath, execSetupTimeouts(sc)), nil
	}, registry.WithHostCapabilities(func(name, cityName, cityPath string) runtime.HostCapabilities {
		script := strings.TrimPrefix(name, "exec:")
		if isLegacyT3BridgeExecScript(script) {
			return runtime.HostCapabilities{}
		}
		return execRuntimeHostCapabilities(script, cityName, cityPath)
	})))
	// "ssh:<[user@]host[:port]>" selects the SSH backend against a fixed
	// endpoint (the anonymous form; the named, structured form with explicit
	// key/known_hosts is a [runtimes.<name>] ssh declaration). Key + known_hosts
	// resolve via ssh's own config (~/.ssh/config).
	must(r.RegisterPrefix("ssh:", func(name string, _ config.SessionConfig, _, _ string) (runtime.Provider, error) {
		ep, err := sessionssh.ParseEndpoint(strings.TrimPrefix(name, "ssh:"))
		if err != nil {
			return nil, err
		}
		return sessionssh.NewSeamBacked(ep), nil
	}))
	// tmux registers both as an exact name and as the fallback: the exact
	// registration makes a pack-declared runtime named "tmux" a collision
	// error instead of a silent shadow of the default provider.
	// tmux runs cfg.PreStart on the host before creating the session
	// (tmux/adapter.go runPreStart), and its panes read the host filesystem.
	tmuxFactory := func(_ string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
		return sessiontmux.NewSeamBackedWithConfig(tmuxConfigFromSession(sc, cityName, cityPath)), nil
	}
	must(r.Register("tmux", tmuxFactory, hostFilesystemAndPreStart))
	r.SetFallback(tmuxFactory, hostFilesystemAndPreStart)
	return r
}

// herdrSessionName names the herdr session a city's herdr provider uses: the
// city's name. With no city name there is none to use, and herdr's own
// "default" session is the user's, whose socket and `herdr session stop` the
// provider would then address, so it refuses instead.
func herdrSessionName(cityName string) (string, error) {
	if strings.TrimSpace(cityName) == "" {
		return "", errors.New(`herdr session provider needs a city name to name its herdr session; refusing to fall back to herdr's "default" session`)
	}
	return cityName, nil
}

// execSetupTimeouts hands an exec provider the [session] setup budget for
// the host pre_start and session_setup it runs for a pack sharing the host
// filesystem.
func execSetupTimeouts(sc config.SessionConfig) sessionexec.Option {
	return sessionexec.WithSetupTimeouts(sc.SetupTimeoutDuration(), sc.SetupMaxTimeoutDuration())
}

// execRuntimeHostCapabilities reports what an exec session runtime — an
// exec:<script> selection or a pack's [runtimes.<name>] — guarantees about
// the controller's host: its handshake, read through the admission probe
// (execReadiness, remembered per version of the script and city) and mapped
// by sessionexec.HostCapabilities, which reads it only through
// ProtocolInfo.SharesHostFS, the predicate the exec provider acts on. So a
// pack declaring locality=local with fs.host reports both capabilities (gc
// stages and runs pre_start on the host for it), and every other pack — a
// container on the host included, or one whose handshake cannot be read —
// reports none. It is a variable so tests can stand in a runtime that
// reports.
var execRuntimeHostCapabilities = func(script, cityName, cityPath string) runtime.HostCapabilities {
	h := execReadiness(script, cityName, cityPath)
	if h.err != nil {
		return runtime.HostCapabilities{}
	}
	return sessionexec.HostCapabilities(h.info)
}

// validatePackRuntimeRegistrations fails city config loading when a
// pack-declared runtime collides with a builtin selection name, so the
// error surfaces at composition instead of at first session construction
// (RUNTIME-SEL-007).
func validatePackRuntimeRegistrations(cfg *config.City) error {
	_, err := runtimeRegistryForCity(cfg)
	return err
}

// runtimeRegistryForCity returns the selection registry for one city: the
// process-global builtins plus the city's pack-declared runtimes
// ([runtimes.<name>] in pack.toml, RUNTIME-SEL-011) registered on a clone,
// so concurrent cities in one process never observe each other's runtimes.
// Each pack runtime resolves to the exec proxy provider bound to its
// declared command. A name collision with a builtin is an error — no
// silent shadowing (RUNTIME-SEL-007) — and registration happens before any
// resolution so the tmux fallback can never swallow a declared name
// (RUNTIME-SEL-006).
func runtimeRegistryForCity(cfg *config.City) (*registry.Registry, error) {
	if cfg == nil || len(cfg.Runtimes) == 0 {
		return runtimeRegistry, nil
	}
	r := runtimeRegistry.Clone()
	names := make([]string, 0, len(cfg.Runtimes))
	for name := range cfg.Runtimes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rt := cfg.Runtimes[name]
		if err := r.Register(name, func(_ string, sc config.SessionConfig, cityName, cityPath string) (runtime.Provider, error) {
			return sessionexec.NewSeamBackedForCity(rt.Command, cityName, cityPath, execSetupTimeouts(sc)), nil
		}, registry.WithHostCapabilities(func(_, cityName, cityPath string) runtime.HostCapabilities {
			return execRuntimeHostCapabilities(rt.Command, cityName, cityPath)
		})); err != nil {
			return nil, fmt.Errorf("pack %q: %w", rt.PackName, err)
		}
	}
	return r, nil
}

// packRuntimeDeclarationChanged reports whether the pack-declared runtime
// backing a selection name differs between two configs. The exec proxy
// binds the declared command at construction time, so a config reload that
// changes (or adds/removes) the declaration behind an unchanged selection
// name must rebuild the provider — the same provider a cold start with the
// new config would construct. Attribution-only changes (the declaring pack
// renamed, same command and protocol) keep the provider.
func packRuntimeDeclarationChanged(oldCfg, newCfg *config.City, name string) bool {
	if oldCfg == nil || newCfg == nil {
		return false
	}
	oldRT, oldOK := oldCfg.Runtimes[name]
	newRT, newOK := newCfg.Runtimes[name]
	if oldOK != newOK {
		return true
	}
	return oldOK && (oldRT.Command != newRT.Command || oldRT.Protocol != newRT.Protocol)
}

// k8sSecretProjectionChanged reports whether a reload changes the Secret
// projections a k8s or hybrid provider captured at construction.
func k8sSecretProjectionChanged(oldCfg, newCfg *config.City, name string) bool {
	if oldCfg == nil || newCfg == nil || (name != "k8s" && name != "hybrid") {
		return false
	}
	return !slices.Equal(oldCfg.Session.K8s.SecretEnv, newCfg.Session.K8s.SecretEnv) ||
		!slices.Equal(oldCfg.Session.K8s.SecretMounts, newCfg.Session.K8s.SecretMounts)
}

// k8sPodIdentityChanged reports whether a reload changes the pod identity
// (run_as_user, run_as_group, fs_group) a k8s or hybrid provider captured at
// construction.
func k8sPodIdentityChanged(oldCfg, newCfg *config.City, name string) bool {
	if oldCfg == nil || newCfg == nil || (name != "k8s" && name != "hybrid") {
		return false
	}
	oldK8s, newK8s := oldCfg.Session.K8s, newCfg.Session.K8s
	return !int64PtrEqual(oldK8s.RunAsUser, newK8s.RunAsUser) ||
		!int64PtrEqual(oldK8s.RunAsGroup, newK8s.RunAsGroup) ||
		!int64PtrEqual(oldK8s.FSGroup, newK8s.FSGroup)
}

// int64PtrEqual reports whether two optional values are both unset or both
// set to the same value.
func int64PtrEqual(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// sessionProviderRebuildNeeded reports whether a reload must rebuild the
// session provider for reasons other than an ACP composition flip: the
// selection name changed, the pack runtime declaration behind it changed, or
// the k8s Secret projections or pod identity a k8s or hybrid provider
// captured changed.
func sessionProviderRebuildNeeded(oldCfg, newCfg *config.City, oldName, newName string) bool {
	return oldName != newName ||
		packRuntimeDeclarationChanged(oldCfg, newCfg, newName) ||
		k8sSecretProjectionChanged(oldCfg, newCfg, newName) ||
		k8sPodIdentityChanged(oldCfg, newCfg, newName)
}

// providerSwapSummaryFor describes a session provider swap for the reload
// message: the name transition, or for an unchanged name, what changed
// behind it.
func providerSwapSummaryFor(oldCfg, newCfg *config.City, oldName, newName string, compositionChanged bool) string {
	if oldName != newName {
		return fmt.Sprintf("%s → %s", displayProviderName(oldName), displayProviderName(newName))
	}
	switch {
	case compositionChanged:
		return fmt.Sprintf("%s ACP composition changed", displayProviderName(newName))
	case k8sSecretProjectionChanged(oldCfg, newCfg, newName):
		return fmt.Sprintf("%s secret projection changed", displayProviderName(newName))
	case k8sPodIdentityChanged(oldCfg, newCfg, newName):
		return fmt.Sprintf("%s pod identity changed", displayProviderName(newName))
	default:
		return fmt.Sprintf("%s runtime declaration changed", displayProviderName(newName))
	}
}

// sessionTransportCompositionChanged reports whether a reload flips whether
// the session provider backing a selection name needs the ACP auto
// composition. resolveSessionTransportProvider decides the composition at
// construction time, so a reload that adds the first ACP agent or provider
// target (or removes the last) must rebuild the provider, as a cold start
// with the new config would. An acp base never composes.
func sessionTransportCompositionChanged(oldCfg, newCfg *config.City, name string) bool {
	if oldCfg == nil || newCfg == nil || name == "acp" {
		return false
	}
	return configWantsACPComposition(oldCfg) != configWantsACPComposition(newCfg)
}

// configWantsACPComposition is the config half of the needsACPWrapper
// decision in resolveSessionTransportProvider: an agent that creates sessions
// on the acp transport, or a provider whose sessions do. The other half, open
// ACP session beads, is not what a reload changes.
func configWantsACPComposition(cfg *config.City) bool {
	for _, a := range cfg.Agents {
		if agentSessionCreateTransport(cfg, a) == "acp" {
			return true
		}
	}
	return hasACPProviderTargets(cfg)
}

// acpProviderConfig maps the [session.acp] city settings onto the ACP
// provider's resolved configuration.
func acpProviderConfig(a config.ACPSessionConfig) sessionacp.Config {
	return sessionacp.Config{
		HandshakeTimeout:  a.HandshakeTimeoutDuration(),
		NudgeBusyTimeout:  a.NudgeBusyTimeoutDuration(),
		OutputBufferLines: a.OutputBufferLinesOrDefault(),
		StopGrace:         a.StopGraceDuration(),
		CancelTimeout:     a.CancelTimeoutDuration(),
	}
}
