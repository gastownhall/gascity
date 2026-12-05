package main

import (
	"slices"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/processenv"
)

// supervisorEnvSource names the tier that supplied a name persisted into the
// supervisor service env. The zero value is gc's own fixed entries.
type supervisorEnvSource int

const (
	// supervisorEnvSourceGC marks an entry gc sets itself.
	supervisorEnvSourceGC supervisorEnvSource = iota
	// supervisorEnvSourceShell marks an entry the implicit scan of the
	// calling shell's environment admitted.
	supervisorEnvSourceShell
	// supervisorEnvSourceExplicit marks a shell value named in
	// GC_SUPERVISOR_ENV.
	supervisorEnvSourceExplicit
	// supervisorEnvSourceSecretsFile marks a value from ${GC_HOME}/secrets.env.
	supervisorEnvSourceSecretsFile
	// supervisorEnvSourceLaunchctl marks a value from `launchctl getenv`.
	supervisorEnvSourceLaunchctl
)

// String returns the label an install report shows for the source.
func (s supervisorEnvSource) String() string {
	switch s {
	case supervisorEnvSourceShell:
		return "shell"
	case supervisorEnvSourceExplicit:
		return "GC_SUPERVISOR_ENV"
	case supervisorEnvSourceSecretsFile:
		return supervisorSecretsEnvFileName
	case supervisorEnvSourceLaunchctl:
		return "launchctl"
	default:
		return "gc"
	}
}

// supervisorTrackedEnv is a service env value with the tier that supplied it.
type supervisorTrackedEnv struct {
	Value  string
	Source supervisorEnvSource
}

// supervisorWithheldEnv is one provider prefix's shell routing names that an
// install did not persist from the shell, because a durable tier supplied
// every secret-class name under the prefix.
type supervisorWithheldEnv struct {
	// Prefix is the provider prefix, for example "ANTHROPIC_".
	Prefix string
	// Dropped are the withheld names the service env does not carry, sorted.
	Dropped []string
	// CredentialSources are the durable tiers that supplied the prefix's
	// secret-class names, in source order.
	CredentialSources []supervisorEnvSource
}

// supervisorProviderTiers records, for one provider prefix, which tiers
// supplied its secret-class names and which routing names the shell scan
// supplied.
type supervisorProviderTiers struct {
	// durable are the durable tiers that supplied a secret-class name.
	durable map[supervisorEnvSource]bool
	// shellSecret is set when the calling shell supplied a secret-class name,
	// through the implicit scan or GC_SUPERVISOR_ENV.
	shellSecret bool
	// shellRouting are the routing-class names the implicit shell scan
	// supplied.
	shellRouting []string
}

// note records one service env entry under the prefix. A setting-class name
// records nothing: it neither carries a credential nor routes a call.
func (p *supervisorProviderTiers) note(name string, class processenv.ProviderEnvClass, source supervisorEnvSource) {
	switch class {
	case processenv.ProviderEnvRouting:
		if source == supervisorEnvSourceShell {
			p.shellRouting = append(p.shellRouting, name)
		}
	case processenv.ProviderEnvSecret:
		switch source {
		case supervisorEnvSourceSecretsFile, supervisorEnvSourceLaunchctl:
			p.durable[source] = true
		case supervisorEnvSourceShell, supervisorEnvSourceExplicit:
			p.shellSecret = true
		}
	}
}

// withholdsShellRouting reports whether the shell supplied routing under the
// prefix while a durable tier supplied every secret-class name.
func (p *supervisorProviderTiers) withholdsShellRouting() bool {
	return len(p.durable) > 0 && !p.shellSecret && len(p.shellRouting) > 0
}

// withhold withholds the prefix's shell routing names from env, and reports
// the removed names.
func (p *supervisorProviderTiers) withhold(prefix string, env map[string]supervisorTrackedEnv) supervisorWithheldEnv {
	group := supervisorWithheldEnv{Prefix: prefix}
	for source := range p.durable {
		group.CredentialSources = append(group.CredentialSources, source)
	}
	slices.Sort(group.CredentialSources)
	sort.Strings(p.shellRouting)
	for _, name := range p.shellRouting {
		delete(env, name)
		group.Dropped = append(group.Dropped, name)
	}
	return group
}

// withholdShellRoutingBesideDurableCredentials keeps a provider's routing
// consistent with the tier its credentials come from. For each provider
// prefix whose secret-class names (processenv.ClassifyProviderEnv) all come
// from secrets.env or launchctl, it withholds every routing-class name the
// implicit shell scan supplied (supervisorProviderTiers.withhold) and reports
// the names it dropped. Secret- and setting-class names and GC_SUPERVISOR_ENV
// opt-ins are never touched, and a setting-class name never decides which
// tier a prefix's credentials come from.
func withholdShellRoutingBesideDurableCredentials(env map[string]supervisorTrackedEnv) []supervisorWithheldEnv {
	byPrefix := make(map[string]*supervisorProviderTiers)
	for name, entry := range env {
		prefix, class := processenv.ClassifyProviderEnv(name)
		if class == processenv.ProviderEnvNone {
			continue
		}
		p := byPrefix[prefix]
		if p == nil {
			p = &supervisorProviderTiers{durable: make(map[supervisorEnvSource]bool)}
			byPrefix[prefix] = p
		}
		p.note(name, class, entry.Source)
	}
	var withheld []supervisorWithheldEnv
	for prefix, p := range byPrefix {
		if !p.withholdsShellRouting() {
			continue
		}
		if group := p.withhold(prefix, env); len(group.Dropped) > 0 {
			withheld = append(withheld, group)
		}
	}
	slices.SortFunc(withheld, func(a, b supervisorWithheldEnv) int {
		return strings.Compare(a.Prefix, b.Prefix)
	})
	return withheld
}
