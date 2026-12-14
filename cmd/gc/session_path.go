package main

import (
	"fmt"
	"os"
	goruntime "runtime"
	"slices"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/searchpath"
)

// sessionPATH is one PATH that agent sessions of a city may start with, as
// the session env merge leaves it, before the reconciler and the API put gc's
// directory first (processenv.PrependGCBinDirToPATH), and what set it.
type sessionPATH struct {
	list   string
	origin string
}

// sessionLauncher is a process that starts sessions, as far as their PATH
// goes. A session inherits its PATH when no env layer sets one, and a layer's
// $PATH reads it, because each layer is expanded against the launcher's own
// environment (expandEnvMap).
type sessionLauncher struct {
	path string
	// name names the launcher's PATH, for a session that inherits it.
	name string
	// expansion qualifies the origin of a layer's PATH whose $PATH reads the
	// launcher's PATH. It is empty for gc's own PATH, the one these checks
	// run with.
	expansion string
}

// sessionLaunchers returns the PATHs of the processes that start a city's
// sessions. gc session new, and the CLI when it resumes a session, start them
// with gc's own PATH, and so does a controller or supervisor run in the
// foreground. The installed supervisor service, whose controllers and API
// start the rest, runs with gc's PATH widened by searchpath.ExpandPath, as its
// service install writes it.
func sessionLaunchers() []sessionLauncher {
	gcPATH := os.Getenv("PATH")
	home, _ := os.UserHomeDir()
	return []sessionLauncher{
		{path: gcPATH, name: "gc's PATH"},
		{
			path:      searchpath.ExpandPath(home, goruntime.GOOS, gcPATH),
			name:      "the supervisor's PATH",
			expansion: " with $PATH as the supervisor's",
		},
	}
}

// sessionPATHFrom returns the PATH a session gets from setting when l starts
// it.
func (l sessionLauncher) sessionPATHFrom(setting envPATH) sessionPATH {
	if !setting.set {
		return sessionPATH{list: l.path, origin: l.name}
	}
	return sessionPATH{list: expandSessionPATH(setting.value, l.path), origin: setting.origin + l.expansion}
}

// expandSessionPATH expands a config-authored PATH value as a launcher whose
// own PATH is launcherPATH expands it: $PATH reads launcherPATH, and every
// other variable reads this process's environment as expandEnvMap reads it,
// through processenv.ExpandSessionEnvValue, which masks the controller-only
// keys.
func expandSessionPATH(value, launcherPATH string) string {
	return os.Expand(value, func(key string) string {
		if key == "PATH" {
			return launcherPATH
		}
		return processenv.ExpandSessionEnvValue("${" + key + "}")
	})
}

// envPATH is the PATH that the env layers of a session env merge leave set:
// the raw config value and the layer that set it. The zero envPATH sets none,
// so the session inherits its launcher's PATH.
type envPATH struct {
	value  string
	origin string
	set    bool
}

// envPATHLayer is one config env layer of a session env merge.
type envPATHLayer struct {
	env    map[string]string
	origin string
}

// lastEnvPATH returns the PATH that the last of layers to set one sets, as
// mergeEnv lets a later layer win.
func lastEnvPATH(layers ...envPATHLayer) envPATH {
	for i := len(layers) - 1; i >= 0; i-- {
		if value, ok := layers[i].env["PATH"]; ok {
			return envPATH{value: value, origin: layers[i].origin, set: true}
		}
	}
	return envPATH{}
}

// agentSessionEnvPATHs returns the PATHs that the env layers of agent a's
// sessions set. Every launch path merges [workspace.env] and then the
// resolved provider's env, which carries the agent's own env
// (config.ResolveProvider). The reconciler then merges the agent's own env
// again (template_resolve.go), while gc session new, the CLI's resume
// (worker_handle.go) and the API (internal/api) stop at the provider's. The
// two differ only when the resolved provider does not carry the agent's env,
// as for an agent that runs a start_command: only the sessions the reconciler
// starts take its own PATH. An agent whose provider does not resolve starts no
// session, so it has none.
func agentSessionEnvPATHs(cfg *config.City, a *config.Agent) []envPATH {
	resolved, err := config.ResolveProvider(a, &cfg.Workspace, cfg.Providers, resolveAnyProviderBinary)
	if err != nil {
		return nil
	}
	own := envPATHLayer{env: a.Env, origin: fmt.Sprintf("the env PATH of agent %q", a.QualifiedName())}
	provider := envPATHLayer{env: resolved.Env, origin: fmt.Sprintf("the env PATH of provider %q", resolved.Name)}
	if _, ok := a.Env["PATH"]; ok {
		// The agent's own PATH is the one ResolveProvider merged over the
		// provider's.
		provider.origin = own.origin
	}
	workspace := envPATHLayer{env: cfg.Workspace.Env, origin: "[workspace.env] PATH"}
	return []envPATH{
		lastEnvPATH(workspace, provider, own),
		lastEnvPATH(workspace, provider),
	}
}

// citySessionPATHs returns each PATH that a session of an agent of the city
// cfg configures may start with, under each launcher (sessionLaunchers), in
// agent order. Agents that share a PATH setting share its entries, and two
// entries can hold the same PATH under different origins. It is empty when
// no agent can start a session.
func citySessionPATHs(cfg *config.City) []sessionPATH {
	if cfg == nil {
		return nil
	}
	var settings []envPATH
	for i := range cfg.Agents {
		for _, setting := range agentSessionEnvPATHs(cfg, &cfg.Agents[i]) {
			if !slices.Contains(settings, setting) {
				settings = append(settings, setting)
			}
		}
	}
	var paths []sessionPATH
	for _, launcher := range sessionLaunchers() {
		for _, setting := range settings {
			paths = append(paths, launcher.sessionPATHFrom(setting))
		}
	}
	return paths
}
