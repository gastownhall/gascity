package doctor

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/workdir"
)

// ProviderPathCheck verifies that the provider command behind every template
// a session can be built from resolves on PATH.
//
// The neighboring provider checks stop short of the host: provider-catalog
// checks that every referenced provider is declared,
// provider-catalog-local-readiness that locally-configured CLIs are listed,
// and provider-parity inspects capability fields under a stub PATH lookup
// (providerParityLookPath).
//
// Every configured template counts, not only those with demand right now: a
// pool at min_active_sessions = 0 is one routed bead away from needing its
// provider. A provider needed only by implicit or suspended agents is a
// warning, because nothing the operator asked to run depends on it. Agents
// that pin start_command are skipped: ResolveProvider never consults PATH for
// them.
type ProviderPathCheck struct {
	cfg      *config.City
	lookPath config.LookPathFunc
}

// NewProviderPathCheck creates a check that resolves every configured agent's
// provider against the supplied PATH lookup (production passes exec.LookPath).
func NewProviderPathCheck(cfg *config.City, lookPath config.LookPathFunc) *ProviderPathCheck {
	return &ProviderPathCheck{cfg: cfg, lookPath: lookPath}
}

// Name returns the check identifier.
func (c *ProviderPathCheck) Name() string { return "provider-path" }

// providerPathFailure is one provider whose command did not resolve, with the
// templates that name it.
type providerPathFailure struct {
	provider string
	command  string
	// required is set when an explicit, active agent or the workspace
	// default needs the provider.
	required bool
	active   []string
	inactive []string
}

// Run resolves each configured agent's provider and reports the ones whose
// command is not on PATH.
//
// Only ErrProviderNotInPATH is reported. Every other resolution error is a
// config fault that config-valid, config-refs and provider-catalog own.
func (c *ProviderPathCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.cfg == nil || c.lookPath == nil {
		r.Status = StatusOK
		r.Message = "no config; nothing to check"
		return r
	}

	var cityPath string
	if ctx != nil {
		cityPath = ctx.CityPath
	}
	var required, unused []string
	var requiredDetails, unusedDetails []string
	for _, f := range c.collectFailures(cityPath) {
		if f.required {
			required = append(required, f.provider)
			requiredDetails = append(requiredDetails, fmt.Sprintf(
				"provider %q command %q is not on PATH: no session can start for %s",
				f.provider, f.command, strings.Join(f.active, ", "),
			))
			continue
		}
		unused = append(unused, f.provider)
		unusedDetails = append(unusedDetails, fmt.Sprintf(
			"provider %q command %q is not on PATH: not used by an active configured agent (only %s)",
			f.provider, f.command, strings.Join(f.inactive, ", "),
		))
	}
	requiredDetails = append(requiredDetails, unusedDetails...)
	r.Details = requiredDetails

	// gc start's warm-up shows the message and hint without the details, so
	// the message names the providers.
	unusedMessage := fmt.Sprintf("%d provider command(s) not on PATH, not used by an active configured agent: %s",
		len(unused), strings.Join(unused, ", "))
	switch {
	case len(required) > 0:
		r.Status = StatusError
		r.Severity = SeverityBlocking
		r.Message = fmt.Sprintf("%d provider command(s) not on PATH: %s", len(required), strings.Join(required, ", "))
		if len(unused) > 0 {
			r.Message += "; " + unusedMessage
		}
		r.FixHint = "install the provider CLI (or point [providers.<name>].command at an installed binary) and re-run; `gc session new <template>` reports the same error for a single template"
	case len(unused) > 0:
		r.Status = StatusWarning
		r.Severity = SeverityAdvisory
		r.Message = unusedMessage
		r.FixHint = "install the provider CLI before using or resuming an agent that names it, or remove its [providers.<name>] entry"
	default:
		r.Status = StatusOK
		r.Message = "every referenced provider command resolves on PATH"
	}
	return r
}

// collectFailures resolves every configured agent and groups the PATH failures
// by provider, so one missing binary shared by twenty agents is one finding.
func (c *ProviderPathCheck) collectFailures(cityPath string) []providerPathFailure {
	byProvider := map[string]*providerPathFailure{}
	resolve := func(agent config.Agent) *providerPathFailure {
		_, err := config.ResolveProvider(&agent, &c.cfg.Workspace, c.cfg.Providers, c.lookPath)
		var notInPath *config.ProviderNotInPATHError
		if !errors.As(err, &notInPath) {
			return nil
		}
		key := notInPath.Provider + "\x00" + notInPath.Command
		f, ok := byProvider[key]
		if !ok {
			f = &providerPathFailure{provider: notInPath.Provider, command: notInPath.Command}
			byProvider[key] = f
		}
		return f
	}

	suspendedRigs := orderFiringCurrentSuspendedRigs(c.cfg, cityPath)
	for _, a := range c.cfg.Agents {
		if a.StartCommand != "" {
			continue
		}
		if strings.TrimSpace(a.Provider) == "" && strings.TrimSpace(c.cfg.Workspace.Provider) == "" {
			continue
		}
		f := resolve(a)
		if f == nil {
			continue
		}
		name := a.QualifiedName()
		switch {
		case a.Suspended:
			f.inactive = append(f.inactive, name+" (suspended)")
		case suspendedRigs[workdir.ConfiguredRigName(cityPath, a, c.cfg.Rigs)]:
			f.inactive = append(f.inactive, name+" (suspended rig)")
		case a.Implicit:
			f.inactive = append(f.inactive, name+" (implicit)")
		default:
			f.required = true
			f.active = append(f.active, name)
		}
	}
	// The workspace default has to resolve even before any agent names it.
	if strings.TrimSpace(c.cfg.Workspace.Provider) != "" {
		if f := resolve(config.Agent{}); f != nil {
			f.required = true
			if len(f.active) == 0 {
				f.active = append(f.active, "workspace default provider")
			}
		}
	}

	failures := make([]providerPathFailure, 0, len(byProvider))
	for _, f := range byProvider {
		sort.Strings(f.active)
		sort.Strings(f.inactive)
		failures = append(failures, *f)
	}
	sort.Slice(failures, func(i, j int) bool {
		if failures[i].provider != failures[j].provider {
			return failures[i].provider < failures[j].provider
		}
		return failures[i].command < failures[j].command
	})
	return failures
}

// CanFix returns false — installing a provider CLI is not something the
// doctor can do on the operator's behalf.
func (c *ProviderPathCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *ProviderPathCheck) Fix(_ *CheckContext) error { return nil }

// WarmupEligible returns true so that gc start names a city that cannot start
// its sessions before handing off to the supervisor. The check is config reads
// plus one PATH lookup per agent, well inside the warm-up deadline.
func (c *ProviderPathCheck) WarmupEligible() bool { return true }
