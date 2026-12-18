package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltversion"
	"github.com/gastownhall/gascity/internal/fsys"
)

var (
	initProbeProvidersReadiness = api.ProbeProviders
	errInitProviderPreflight    = errors.New("provider readiness preflight failed")
	errDoltConfigKeyMissing     = errors.New("dolt config key missing")
)

type initFinalizeOptions struct {
	skipProviderReadiness bool
	showProgress          bool
	commandName           string
	noStart               bool
	hostedDolt            hostedDoltInitOptions
}

type initProviderTarget struct {
	RefName     string
	ProbeName   string
	DisplayName string
}

func finalizeInit(cityPath string, stdout, stderr io.Writer, opts initFinalizeOptions) int {
	EnsureBuiltinRuntimeAssets(cityPath, os.Stderr) //nolint:errcheck // best-effort; needed before dependency and provider checks
	// Record the selected provider owner before any dependency or readiness
	// work. Either path can fail after the scaffold exists; a later gc start
	// must therefore see the same pending topology rather than seed a legacy
	// managed store.
	if err := persistFreshProviderOwnership(cityPath, opts.hostedDolt); err != nil {
		fmt.Fprintf(stderr, "%s: recording provider-owned beads scope: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Check the running supervisor before the slow dependency and readiness
	// work: a supervisor from a different gc installation would run this
	// city with the wrong binary.
	if !opts.noStart {
		if proceed, _ := checkSupervisorBinaryBeforeRegister(opts.commandName, stderr, true); !proceed {
			fmt.Fprintf(stderr, "%s: city created at %s but not registered; after fixing the supervisor, run 'gc start' there\n", opts.commandName, cityPath) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	// Check hard binary dependencies before handing off to the supervisor.
	// Without this, missing deps (tmux, git, dolt, bd) cause the supervisor
	// to fail-loop silently — the user never sees the error.
	if missing := checkHardDependencies(cityPath); len(missing) > 0 {
		fmt.Fprintf(stderr, "%s: missing required dependencies:\n\n", opts.commandName) //nolint:errcheck // best-effort stderr
		for _, dep := range missing {
			fmt.Fprintf(stderr, "  - %s", dep.name) //nolint:errcheck // best-effort stderr
			if dep.installHint != "" {
				fmt.Fprintf(stderr, "\n    Install: %s", dep.installHint) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintln(stderr) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr)                                                                                 //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: install the missing dependencies, then run 'gc start'\n", opts.commandName) //nolint:errcheck // best-effort stderr
		return 1
	}
	if status := checkDoltAuthorIdentity(cityPath); status.blocked() {
		printDoltAuthorIdentityBlock(stderr, opts.commandName, status)
		return 1
	}
	if err := ensureLegacyNamedPacksCached(cityPath); err != nil {
		fmt.Fprintf(stderr, "%s: fetching packs: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if opts.showProgress {
		if opts.skipProviderReadiness {
			logInitProgress(stdout, 6, "Skipping provider readiness checks")
		} else {
			logInitProgress(stdout, 6, "Checking provider readiness")
		}
	}
	if !opts.skipProviderReadiness {
		if err := runInitProviderPreflight(cityPath, stdout, stderr, opts.commandName); err != nil {
			return 1
		}
	} else if !opts.showProgress && stdout != nil {
		fmt.Fprintln(stdout, "Skipping provider readiness checks.") //nolint:errcheck // best-effort stdout
	}
	if err := ensureInitRemoteImportsInstalled(cityPath); err != nil {
		fmt.Fprintf(stderr, "%s: installing imports: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	hasRemoteImports, err := initHasRemoteImports(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: reading imports for provider readiness: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Load config to resolve explicit HQ prefix (workspace.prefix field).
	// Config must be loadable at this point — using DeriveBeadsPrefix as a
	// silent fallback would create a prefix mismatch between init and runtime.
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "%s: loading config for prefix resolution: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := opts.hostedDolt.registerSelectorEndpointForInit(cityPath); err != nil {
		fmt.Fprintf(stderr, "%s: configuring selector endpoint: %v\n", opts.commandName, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !opts.skipProviderReadiness && hasRemoteImports {
		if err := runInitProviderPreflightForConfig(cityPath, cfg, stdout, stderr, opts.commandName); err != nil {
			return 1
		}
	}
	prefix := config.EffectiveHQPrefix(cfg)
	if _, err := initDirIfReady(cityPath, cityPath, prefix); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", opts.commandName, err)        //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, `hint: run "gc doctor" for diagnostics`) //nolint:errcheck // best-effort stderr
		return 1
	}
	if opts.noStart {
		if opts.showProgress {
			logInitProgress(stdout, 7, "Skipping supervisor startup")
		} else if stdout != nil {
			fmt.Fprintln(stdout, "Skipping supervisor startup.") //nolint:errcheck // best-effort stdout
		}
		if stdout != nil {
			fmt.Fprintf(stdout, "Next: cd %s && gc start\n", shellQuotePath(cityPath)) //nolint:errcheck // best-effort stdout
		}
		return 0
	}
	if opts.showProgress {
		logInitProgress(stdout, 7, "Registering city with supervisor")
	}
	return registerCityWithSupervisor(cityPath, stdout, stderr, opts.commandName, opts.showProgress)
}

func maybePrintWizardProviderGuidance(wiz wizardConfig, stdout io.Writer) {
	if !wiz.interactive || wiz.provider == "" || stdout == nil {
		return
	}
	if !api.SupportsProviderReadiness(wiz.provider) {
		return
	}
	items, err := initProbeProvidersReadiness(context.Background(), []string{wiz.provider}, false)
	if err != nil {
		return
	}
	item, ok := items[wiz.provider]
	if !ok {
		return
	}
	msg := wizardProviderGuidanceMessage(item)
	if msg == "" {
		return
	}
	fmt.Fprintln(stdout, "")  //nolint:errcheck // best-effort stdout
	fmt.Fprintln(stdout, msg) //nolint:errcheck // best-effort stdout
}

func wizardProviderGuidanceMessage(item api.ReadinessItem) string {
	switch item.Status {
	case api.ProbeStatusConfigured:
		return ""
	case api.ProbeStatusNeedsAuth:
		return fmt.Sprintf("Note: %s is not signed in yet. gc init will stop before startup until it is configured.", item.DisplayName)
	case api.ProbeStatusNotInstalled:
		return fmt.Sprintf("Note: %s is not installed. gc init will stop before startup until it is available.", item.DisplayName)
	case api.ProbeStatusInvalidConfiguration:
		return fmt.Sprintf("Note: %s is configured in a mode Gas City cannot use. gc init will stop before startup until it is fixed.", item.DisplayName)
	case api.ProbeStatusProbeError:
		return fmt.Sprintf("Note: Gas City could not verify %s yet. gc init will check again before startup.", item.DisplayName)
	default:
		return ""
	}
}

func runInitProviderPreflight(cityPath string, stdout, stderr io.Writer, commandName string) error {
	cfg, err := loadInitProviderPreflightConfig(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: city created, but startup is blocked by configuration loading\n", commandName) //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: loading config for provider readiness: %v\n", commandName, err)                //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: fix the config issue, then run 'gc start'\n", commandName)                     //nolint:errcheck // best-effort stderr
		return errInitProviderPreflight
	}
	return runInitProviderPreflightForConfig(cityPath, cfg, stdout, stderr, commandName)
}

func runInitProviderPreflightForConfig(cityPath string, cfg *config.City, stdout, stderr io.Writer, commandName string) error {
	ensureInitArtifacts(cityPath, stderr, commandName)
	if err := seedDeferredManagedBeadsBeforeProviderReadiness(cityPath, cfg); err != nil {
		fmt.Fprintf(stderr, "%s: city created, but startup is blocked by bead store initialization\n", commandName) //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: initializing canonical bead store files: %v\n", commandName, err)                  //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: fix the bead store issue, then run 'gc start'\n", commandName)                     //nolint:errcheck // best-effort stderr
		return errInitProviderPreflight
	}
	targets, warnings, err := collectInitProviderTargets(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "%s: city created, but startup is blocked by provider resolution\n", commandName) //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: %v\n", commandName, err)                                                     //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: fix the provider issue, then run 'gc start'\n", commandName)                 //nolint:errcheck // best-effort stderr
		return errInitProviderPreflight
	}
	for _, warning := range warnings {
		fmt.Fprintln(stdout, warning) //nolint:errcheck // best-effort stdout
	}
	if len(targets) == 0 {
		return nil
	}

	probeNames := uniqueProbeNames(targets)
	items, err := initProbeProvidersReadiness(context.Background(), probeNames, true)
	if err != nil {
		fmt.Fprintf(stderr, "%s: city created, but startup is blocked by provider readiness\n", commandName) //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: checking provider readiness: %v\n", commandName, err)                       //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: fix the provider issue, then run 'gc start'\n", commandName)                //nolint:errcheck // best-effort stderr
		return errInitProviderPreflight
	}

	var blockers []initProviderTarget
	for _, target := range targets {
		item, ok := items[target.ProbeName]
		if !ok || item.Status == api.ProbeStatusConfigured {
			continue
		}
		blockers = append(blockers, target)
	}
	if len(blockers) == 0 {
		return nil
	}

	fmt.Fprintf(stderr, "%s: city created, but startup is blocked by provider readiness\n", commandName) //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, "")                                                                             //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, "Referenced providers not ready:")                                              //nolint:errcheck // best-effort stderr
	for _, blocker := range blockers {
		item := items[blocker.ProbeName]
		fmt.Fprintf(stderr, "- %s: %s\n", blocker.DisplayName, providerStatusSummary(item.Status)) //nolint:errcheck // best-effort stderr
		if fix := providerStatusFixHint(blocker.ProbeName, item.Status); fix != "" {
			fmt.Fprintf(stderr, "  Fix: %s\n", fix) //nolint:errcheck // best-effort stderr
		}
	}
	fmt.Fprintln(stderr, "")                                                                          //nolint:errcheck // best-effort stderr
	fmt.Fprintf(stderr, "Next: cd %s && gc start\n", shellQuotePath(cityPath))                        //nolint:errcheck // best-effort stderr
	fmt.Fprintf(stderr, "Override: gc init --skip-provider-readiness %s\n", shellQuotePath(cityPath)) //nolint:errcheck // best-effort stderr
	return errInitProviderPreflight
}

func initHasRemoteImports(cityPath string) (bool, error) {
	allImports, err := collectAllImportsFS(cityPath)
	if err != nil {
		return false, err
	}
	return hasRemoteImport(allImports), nil
}

func loadInitProviderPreflightConfig(cityPath string) (*config.City, error) {
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err == nil {
		return cfg, nil
	}
	// Fresh init can check provider readiness before PackV2 remote imports
	// have been installed. In that bootstrap-only case, fall back to raw
	// city.toml so workspace.provider still gets checked before any network
	// fetch. Other include/load errors remain startup-blocking.
	if !strings.Contains(err.Error(), "remote import") || !strings.Contains(err.Error(), "gc import install") {
		return nil, err
	}
	rawCfg, rawErr := config.Load(fsys.OSFS{}, tomlPath)
	if rawErr != nil {
		return nil, err
	}
	return rawCfg, nil
}

func collectInitProviderTargets(cfg *config.City) ([]initProviderTarget, []string, error) {
	builtins := config.BuiltinProviders()
	providerRefs := explicitProviderRefs(cfg)
	targets := make([]initProviderTarget, 0, len(providerRefs))
	var warnings []string
	seenTargets := make(map[string]struct{}, len(providerRefs))
	seenWarnings := make(map[string]struct{}, len(providerRefs))
	for _, ref := range providerRefs {
		if _, err := config.ResolveProvider(&config.Agent{Provider: ref}, &cfg.Workspace, cfg.Providers, initLookPath); err != nil {
			return nil, nil, fmt.Errorf("provider %q: %w", ref, err)
		}

		displayName := ref
		if spec, ok := cfg.Providers[ref]; ok && strings.TrimSpace(spec.DisplayName) != "" {
			displayName = strings.TrimSpace(spec.DisplayName)
		} else if spec, ok := builtins[ref]; ok && strings.TrimSpace(spec.DisplayName) != "" {
			displayName = strings.TrimSpace(spec.DisplayName)
		}

		probeName := providerReadinessProbeName(ref, cfg)
		if probeName == "" {
			if _, ok := seenWarnings[ref]; ok {
				continue
			}
			seenWarnings[ref] = struct{}{}
			warnings = append(warnings,
				fmt.Sprintf("Note: %s is referenced, but Gas City cannot verify its login state automatically yet.", displayName))
			continue
		}

		key := ref + "\x00" + probeName
		if _, ok := seenTargets[key]; ok {
			continue
		}
		seenTargets[key] = struct{}{}
		targets = append(targets, initProviderTarget{
			RefName:     ref,
			ProbeName:   probeName,
			DisplayName: displayName,
		})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].DisplayName < targets[j].DisplayName })
	sort.Strings(warnings)
	return targets, warnings, nil
}

func explicitProviderRefs(cfg *config.City) []string {
	seen := make(map[string]struct{})
	var refs []string
	if name := strings.TrimSpace(cfg.Workspace.Provider); name != "" {
		seen[name] = struct{}{}
		refs = append(refs, name)
	}
	for _, agent := range cfg.Agents {
		if agent.StartCommand != "" {
			continue
		}
		name := strings.TrimSpace(agent.Provider)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		refs = append(refs, name)
	}
	sort.Strings(refs)
	return refs
}

func seedDeferredManagedBeadsBeforeProviderReadiness(cityPath string, cfg *config.City) error {
	if cfg == nil {
		return nil
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	if !workspaceUsesManagedBdStoreContract(cityPath, cfg.Rigs) {
		return nil
	}
	if owned, err := scopeProviderOwned(cityPath, cityPath); err != nil {
		return err
	} else if !owned && scopeUsesManagedBdStoreContract(cityPath, cityPath) {
		if err := seedDeferredManagedBeadsErr(cityPath, cityPath, config.EffectiveHQPrefix(cfg), ""); err != nil {
			return err
		}
	}
	for _, rig := range cfg.Rigs {
		if strings.TrimSpace(rig.Path) == "" || !rigUsesManagedBdStoreContract(cityPath, rig) {
			continue
		}
		owned, err := scopeProviderOwned(cityPath, rig.Path)
		if err != nil {
			return fmt.Errorf("rig %q ownership: %w", rig.Name, err)
		}
		if !owned {
			if err := seedDeferredManagedBeadsErr(cityPath, rig.Path, rig.EffectivePrefix(), ""); err != nil {
				return fmt.Errorf("rig %q: %w", rig.Name, err)
			}
		}
	}
	return nil
}

func providerReadinessProbeName(ref string, cfg *config.City) string {
	if api.SupportsProviderReadiness(ref) {
		return ref
	}
	spec, ok := cfg.Providers[ref]
	if !ok {
		return ""
	}
	candidate := strings.TrimSpace(spec.PathCheck)
	if candidate == "" {
		command := strings.TrimSpace(spec.Command)
		if command != "" && !strings.ContainsAny(command, " \t") {
			candidate = command
		}
	}
	candidate = filepath.Base(candidate)
	if api.SupportsProviderReadiness(candidate) {
		return candidate
	}
	return ""
}

func providerStatusSummary(status string) string {
	switch status {
	case api.ProbeStatusNeedsAuth:
		return "needs authentication"
	case api.ProbeStatusNotInstalled:
		return "is not installed"
	case api.ProbeStatusInvalidConfiguration:
		return "has an unsupported configuration"
	case api.ProbeStatusProbeError:
		return "could not be verified"
	default:
		return status
	}
}

func providerStatusFixHint(probeName, status string) string {
	switch probeName {
	case "claude":
		switch status {
		case api.ProbeStatusNeedsAuth:
			return "run `claude auth login`, or run `claude setup-token` and export `CLAUDE_CODE_OAUTH_TOKEN` for headless environments"
		case api.ProbeStatusNotInstalled:
			return "install Claude Code"
		case api.ProbeStatusInvalidConfiguration:
			return "use first-party Claude Code login (`claude.ai` or `oauth_token` / `firstParty`)"
		case api.ProbeStatusProbeError:
			return "run `claude auth status --json` and fix the local Claude setup"
		}
	case "codex":
		switch status {
		case api.ProbeStatusNeedsAuth:
			return "sign in to Codex CLI with ChatGPT auth"
		case api.ProbeStatusNotInstalled:
			return "install Codex CLI"
		case api.ProbeStatusInvalidConfiguration:
			return "switch Codex CLI to ChatGPT auth; API-key mode is not supported here"
		case api.ProbeStatusProbeError:
			return "check ~/.codex/auth.json and the local Codex installation"
		}
	case "gemini":
		switch status {
		case api.ProbeStatusNeedsAuth:
			return "sign in to Gemini CLI with personal OAuth"
		case api.ProbeStatusNotInstalled:
			return "install Gemini CLI"
		case api.ProbeStatusInvalidConfiguration:
			return "use Gemini CLI personal OAuth; API-key and ADC modes are not supported here"
		case api.ProbeStatusProbeError:
			return "check ~/.gemini/settings.json and oauth_creds.json"
		}
	case "pi":
		switch status {
		case api.ProbeStatusNeedsAuth:
			return "authenticate pi so it writes ~/.pi/agent/auth.json"
		case api.ProbeStatusNotInstalled:
			return "install the pi coding agent"
		case api.ProbeStatusProbeError:
			return "check ~/.pi/agent/auth.json and the local pi installation"
		}
	}
	return ""
}

func uniqueProbeNames(targets []initProviderTarget) []string {
	seen := make(map[string]struct{}, len(targets))
	var names []string
	for _, target := range targets {
		if _, ok := seen[target.ProbeName]; ok {
			continue
		}
		seen[target.ProbeName] = struct{}{}
		names = append(names, target.ProbeName)
	}
	sort.Strings(names)
	return names
}

func shellQuotePath(path string) string {
	return shellQuotePathForOS(path, runtime.GOOS)
}

func shellQuotePathForOS(path, goos string) string {
	if goos == "windows" {
		return shellQuoteWindowsPath(path)
	}
	return shellQuotePOSIXPath(path)
}

func shellQuotePOSIXPath(path string) string {
	if path == "" {
		return "''"
	}
	if strings.IndexFunc(path, func(r rune) bool {
		return (r < 'a' || r > 'z') &&
			(r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') &&
			r != '/' &&
			r != '.' &&
			r != '_' &&
			r != '-'
	}) == -1 {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func shellQuoteWindowsPath(path string) string {
	if path == "" {
		return `""`
	}
	if strings.IndexFunc(path, func(r rune) bool {
		return (r < 'a' || r > 'z') &&
			(r < 'A' || r > 'Z') &&
			(r < '0' || r > '9') &&
			r != '/' &&
			r != '\\' &&
			r != ':' &&
			r != '.' &&
			r != '_' &&
			r != '-'
	}) == -1 {
		return path
	}
	return `"` + strings.ReplaceAll(path, `"`, `""`) + `"`
}

// missingDep describes a hard dependency that is missing or too old.
type missingDep struct {
	name        string
	installHint string
}

// initLookPath is the exec.LookPath function used by checkHardDependencies.
// Tests can override this to simulate missing binaries.
var initLookPath = exec.LookPath

var initRunVersionCommandContext = exec.CommandContext

// initProbeAttemptTimeouts bounds each attempt of a local CLI probe
// ("dolt config --get", "<binary> version"). These commands normally finish
// in milliseconds, but on a heavily loaded host process startup alone can
// exceed a few seconds. A probe whose attempt hits its deadline is retried
// with the next, longer budget; a probe that exits on its own (success or
// failure) is never retried, so real errors surface immediately.
var initProbeAttemptTimeouts = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}

// initProbeRetryBackoff is the pause between timed-out probe attempts.
var initProbeRetryBackoff = 500 * time.Millisecond

// initDoltIdentityProbeTotal caps the time all Dolt identity probes of one
// preflight (user.name and user.email) may take together, so a hung dolt
// stops startup with an error instead of stalling it for minutes.
var initDoltIdentityProbeTotal = 60 * time.Second

// initProbeWaitDelay bounds how long a probe waits for its output pipes
// after the process is killed, in case a grandchild still holds them.
const initProbeWaitDelay = time.Second

// initProbeNotice receives the one-line notice printed before each retry
// of a slow probe. Overridable for tests.
var initProbeNotice io.Writer = os.Stderr

// errInitProbeTimedOut marks a probe that exhausted its attempt budgets or
// the caller's overall deadline.
var errInitProbeTimedOut = errors.New("probe timed out")

// runInitProbeWithRetry runs attempt with each budget in
// initProbeAttemptTimeouts, bounded by parent's deadline, until an attempt
// completes before its own deadline. Each retry prints a one-line notice to
// initProbeNotice. It returns the first attempt's result that did not time
// out, or an error wrapping errInitProbeTimedOut naming the probe and the
// time spent.
func runInitProbeWithRetry(parent context.Context, name string, attempt func(ctx context.Context) error) error {
	start := time.Now()
	budgets := initProbeAttemptTimeouts
	for i, budget := range budgets {
		if parent.Err() != nil {
			break
		}
		if i > 0 {
			fmt.Fprintf(initProbeNotice, "%s probe slow, retrying (attempt %d, %s)\n", name, i+1, budget) //nolint:errcheck // best-effort notice
		}
		ctx, cancel := context.WithTimeout(parent, budget)
		err := attempt(ctx)
		timedOut := ctx.Err() != nil
		cancel()
		if !timedOut {
			return err
		}
		if i < len(budgets)-1 && initProbeRetryBackoff > 0 {
			select {
			case <-parent.Done():
			case <-time.After(initProbeRetryBackoff):
			}
		}
	}
	return fmt.Errorf("%s %w after %s", name, errInitProbeTimedOut, time.Since(start).Round(time.Millisecond))
}

var initRunDoltConfigGet = func(ctx context.Context, key string) (string, error) {
	var value, stderrText string
	err := runInitProbeWithRetry(ctx, "dolt identity", func(ctx context.Context) error {
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "dolt", "config", "--global", "--get", key)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		cmd.WaitDelay = initProbeWaitDelay
		runErr := cmd.Run()
		value = strings.TrimSpace(stdout.String())
		stderrText = strings.TrimSpace(stderr.String())
		return runErr
	})
	if errors.Is(err, errInitProbeTimedOut) {
		return "", err
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && value == "" && stderrText == "" {
			return "", errDoltConfigKeyMissing
		}
		if stderrText != "" {
			return value, fmt.Errorf("%w: %s", err, stderrText)
		}
		return value, err
	}
	return value, nil
}

// initRunVersion runs "<binary> version", with flags after the verb, and
// returns the first line. bd's reads pass bdVersionTextFlag
// (readBDVersionLine). Tests can override this.
var initRunVersion = func(binary string, flags ...string) (string, error) {
	var out []byte
	err := runInitProbeWithRetry(context.Background(), binary+" version", func(ctx context.Context) error {
		cmd := initRunVersionCommandContext(ctx, binary, append([]string{"version"}, flags...)...)
		cmd.WaitDelay = initProbeWaitDelay
		var runErr error
		out, runErr = cmd.Output()
		return runErr
	})
	if err != nil {
		return "", err
	}
	line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	return line, nil
}

// Minimum versions for beads-provider binaries.
const (
	doltMinVersion = doltversion.ManagedMin // sql-server features used by gc-beads-bd
	// bdMinVersion is the bottom of the supported bd range
	// (bd_version_range.go) for every scope, the minimum-supported bd that
	// deps.env BD_PREV_VERSION pins; the range's ceiling is
	// bdSupportedMaxExclusive.
	bdMinVersion = "1.3.0"
	// Fresh provider-owned scopes use bd's persisted ownership and transport
	// contract, introduced with the 1.3 release. Since the v1.5.2 bridge it
	// equals bdMinVersion, which every scope already requires.
	bdFreshProviderMinVersion = "1.3.0"
)

// checkHardDependencies verifies that all required binaries are available
// (and meet minimum version requirements) before handing off to the supervisor.
// Returns a list of missing or outdated deps. Without this check, missing
// binaries cause the supervisor to fail-loop silently and the user never
// sees the actual error.
func checkHardDependencies(cityPath string) []missingDep {
	type dep struct {
		name                string
		executable          string // looked up and asked for its version; empty = name
		installHint         string
		minVersion          string      // empty = no version check
		maxVersionExclusive string      // empty = no ceiling
		condition           func() bool // if non-nil, only checked when true
		available           func() bool // if non-nil, custom availability probe
	}

	needsBd := initNeedsBdTooling(cityPath)
	// The bd the city's stores run: its workspace pin, else bd on PATH.
	bdBinary := "bd"
	if needsBd {
		bdBinary = cityBDBinary(cityPath)
	}
	// Each `<binary> version` runs at most once per check, failure included:
	// bd's verdict also picks the Dolt floor below, and a hung bd must not pay
	// the probe's retry budget twice. The city's bd goes through
	// cachedBDVersion, so gc start's store schema probe reuses this read. A bd
	// whose version cannot be read is allowed, like an unrecognized one, with
	// one warning per binary.
	type versionRead struct {
		line string
		err  error
	}
	versionReads := map[string]versionRead{}
	readVersion := func(name, binary string) (string, error) {
		if r, ok := versionReads[binary]; ok {
			return r.line, r.err
		}
		var r versionRead
		if needsBd && binary == bdBinary {
			v, err := cachedBDVersion(binary)
			r = versionRead{line: v.Raw, err: err}
			if err != nil && bdVersionUnreadableFirstReport(binary) {
				bdVersionGuardWarn(bdVersionUnreadableMessage(err))
			}
		} else {
			r.line, r.err = readDepVersionLine(name, binary)
		}
		versionReads[binary] = r
		return r.line, r.err
	}
	doltRequiredVersion := doltMinVersion
	if needsBd {
		if _, err := initLookPath(bdBinary); err == nil {
			if line, err := readVersion("bd", bdBinary); err == nil && bdNeedsDolt26(classifyBDVersionLine(line)) &&
				compareVersions(doltRequiredVersion, bd14DoltMinVersion) < 0 {
				doltRequiredVersion = bd14DoltMinVersion
			}
		}
	}

	deps := []dep{
		{
			name:        "tmux",
			installHint: "https://github.com/tmux/tmux/wiki/Installing",
		},
		{
			name:        "jq",
			installHint: "brew install jq (macOS) or apt install jq (Linux)",
		},
		{
			name:        "git",
			installHint: "https://git-scm.com/downloads",
		},
		{
			name:        "dolt",
			installHint: "https://github.com/dolthub/dolt/releases",
			minVersion:  doltRequiredVersion,
			condition:   func() bool { return needsBd },
		},
		{
			name:                "bd",
			executable:          bdBinary,
			installHint:         "https://github.com/gastownhall/beads/releases",
			minVersion:          bdMinVersion,
			maxVersionExclusive: bdSupportedMaxExclusive,
			condition:           func() bool { return needsBd },
		},
		{
			name:        "flock",
			installHint: "brew install flock (macOS) or apt install util-linux (Linux)",
			condition:   func() bool { return needsBd },
		},
		{
			name:        "timeout/gtimeout/python3",
			installHint: "install GNU coreutils timeout/gtimeout or python3",
			condition:   func() bool { return needsBd },
			available: func() bool {
				return initAnyToolAvailable("timeout", "gtimeout", "python3")
			},
		},
		{
			name:        "pgrep",
			installHint: "brew install proctools (macOS) or apt install procps (Linux)",
		},
		{
			name:        "lsof",
			installHint: "brew install lsof (macOS) or apt install lsof (Linux)",
		},
	}

	var missing []missingDep
	for _, d := range deps {
		if d.condition != nil && !d.condition() {
			continue
		}
		if d.available != nil {
			if !d.available() {
				missing = append(missing, missingDep{
					name:        d.name,
					installHint: d.installHint,
				})
			}
			continue
		}
		executable := d.name
		if d.executable != "" {
			executable = d.executable
		}
		if _, err := initLookPath(executable); err != nil {
			missing = append(missing, missingDep{
				name:        d.name,
				installHint: d.installHint,
			})
			continue
		}
		if d.minVersion != "" {
			line, err := readVersion(d.name, executable)
			if err != nil {
				continue
			}
			ver, ok, reason := depVersionInRange(d.name, line, d.minVersion, d.maxVersionExclusive)
			if ver != "" && ok && d.name == "bd" {
				// An http scope raises the floor to bdHTTPMinVersion; any
				// other city takes the range check alone.
				if v := classifyBDVersionLine(line); bdRefusedForHTTPScope(v, cityPath) {
					if bdVersionGuardWarnOnly() {
						bdVersionGuardWarn(bdHTTPFloorWarning(v, bdBinary))
						continue
					}
					missing = append(missing, missingDep{name: bdHTTPFloorRefusal(v, bdBinary)})
				}
			}
			if ver == "" || ok {
				continue
			}
			if d.maxVersionExclusive == "" {
				missing = append(missing, missingDep{
					name:        fmt.Sprintf("%s (found v%s, %s)", d.name, ver, reason),
					installHint: d.installHint,
				})
				continue
			}
			if d.name == "bd" && bdVersionGuardWarnOnly() {
				// The warning carries no fix hint, so it names a pinned bd
				// itself: the operator's own `bd version` may report a
				// different bd from PATH.
				bdVersionGuardWarn(fmt.Sprintf("bd v%s%s is outside the supported range (%s); continuing because %s",
					ver, bdPinnedAt(bdBinary), reason, bdVersionGuardOverrideText()))
				continue
			}
			installHint := d.installHint
			if d.name == "bd" {
				installHint = bdOutOfRangeFixHint(bdBinary)
			}
			missing = append(missing, missingDep{
				name:        fmt.Sprintf("%s (found v%s; %s)", d.name, ver, reason),
				installHint: installHint,
			})
		}
	}
	return missing
}

type doltAuthorIdentityProbeError struct {
	key string
	err error
}

type doltAuthorIdentityStatus struct {
	missingKeys []string
	probeErrors []doltAuthorIdentityProbeError
}

func (s doltAuthorIdentityStatus) blocked() bool {
	return len(s.missingKeys) > 0 || len(s.probeErrors) > 0
}

func checkDoltAuthorIdentity(cityPath string) doltAuthorIdentityStatus {
	if !initNeedsLocalDoltIdentity(cityPath) {
		return doltAuthorIdentityStatus{}
	}
	if _, err := initLookPath("dolt"); err != nil {
		return doltAuthorIdentityStatus{}
	}
	var status doltAuthorIdentityStatus
	ctx, cancel := context.WithTimeout(context.Background(), initDoltIdentityProbeTotal)
	defer cancel()
	for _, key := range []string{"user.name", "user.email"} {
		value, err := initRunDoltConfigGet(ctx, key)
		value = strings.TrimSpace(value)
		if errors.Is(err, errDoltConfigKeyMissing) && value == "" {
			status.missingKeys = append(status.missingKeys, key)
			continue
		}
		if err != nil {
			status.probeErrors = append(status.probeErrors, doltAuthorIdentityProbeError{
				key: key,
				err: err,
			})
			continue
		}
		if value == "" {
			status.missingKeys = append(status.missingKeys, key)
		}
	}
	return status
}

func initNeedsLocalDoltIdentity(cityPath string) bool {
	if gcDoltSkip() {
		return false
	}

	cfg, ok := initConfigForBdTooling(cityPath)
	var cityCfg *config.City
	if ok {
		cityCfg = cfg
	}
	if cityUsesBdStoreContract(cityPath) && initScopeNeedsLocalDoltIdentity(cityPath, cityPath, cityCfg) {
		return true
	}
	if !ok {
		return false
	}
	for _, rig := range cfg.Rigs {
		if rigUsesManagedBdStoreContract(cityPath, rig) && initScopeNeedsLocalDoltIdentity(cityPath, rig.Path, cfg) {
			return true
		}
	}
	return false
}

func initScopeNeedsLocalDoltIdentity(cityPath, scopeRoot string, cfg *config.City) bool {
	bound, err := scopeStoreIsExternallyBound(cityPath, scopeRoot)
	if err != nil {
		return true
	}
	if bound {
		return false
	}
	return !initScopeUsesExternalDolt(cityPath, scopeRoot, cfg)
}

func initScopeUsesExternalDolt(cityPath, scopeRoot string, cfg *config.City) bool {
	if samePath(scopeRoot, cityPath) {
		if target, ok, err := canonicalScopeDoltTarget(cityPath, cityPath); ok {
			if err != nil {
				return false
			}
			return target.External
		}
		if isExternalDolt(cityPath) {
			return true
		}
		if cfg != nil {
			host, port := configuredExternalDoltTargetForCity(cfg.Dolt)
			return host != "" || port != ""
		}
		return false
	}

	target, ok, err := canonicalScopeDoltTarget(cityPath, scopeRoot)
	if err == nil && ok {
		return target.External
	}
	if cfg == nil {
		return isExternalDolt(cityPath)
	}
	for _, rig := range cfg.Rigs {
		if samePath(rig.Path, scopeRoot) {
			host, port := configuredExternalDoltTargetForRig(rig)
			if host != "" || port != "" {
				return true
			}
			break
		}
	}
	host, port := configuredExternalDoltTargetForCity(cfg.Dolt)
	return host != "" || port != "" || isExternalDolt(cityPath)
}

func printDoltAuthorIdentityBlock(stderr io.Writer, commandName string, status doltAuthorIdentityStatus) {
	fmt.Fprintf(stderr, "%s: city created, but startup is blocked by Dolt author identity\n\n", commandName) //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, "Managed bd storage requires Dolt author identity before it can initialize.")       //nolint:errcheck // best-effort stderr

	if len(status.probeErrors) > 0 {
		fmt.Fprintln(stderr, "")                                //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "Could not verify Dolt identity:") //nolint:errcheck // best-effort stderr
		for _, probeErr := range status.probeErrors {
			fmt.Fprintf(stderr, "  - %s: %v\n", probeErr.key, probeErr.err) //nolint:errcheck // best-effort stderr
		}
	}

	if len(status.missingKeys) > 0 {
		fmt.Fprintln(stderr, "")                     //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "Missing Dolt config:") //nolint:errcheck // best-effort stderr
		for _, key := range status.missingKeys {
			fmt.Fprintf(stderr, "  - %s\n", key) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr, "")                                                             //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, `Set it with:`)                                                 //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, `  dolt config --global --add user.name "Your Name"`)           //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, `  dolt config --global --add user.email "you@example.com"`)    //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "")                                                             //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "%s: set the Dolt identity, then run 'gc start'\n", commandName) //nolint:errcheck // best-effort stderr
		return
	}

	fmt.Fprintln(stderr, "")                                                                             //nolint:errcheck // best-effort stderr
	fmt.Fprintf(stderr, "%s: resolve the Dolt identity probe error, then run 'gc start'\n", commandName) //nolint:errcheck // best-effort stderr
}

func initAnyToolAvailable(names ...string) bool {
	for _, name := range names {
		if _, err := initLookPath(name); err == nil {
			return true
		}
	}
	return false
}

func initNeedsBdTooling(cityPath string) bool {
	if providerUsesBdStoreContract(rawBeadsProvider(cityPath)) {
		return true
	}
	cfg, ok := initConfigForBdTooling(cityPath)
	if !ok {
		return false
	}
	return workspaceUsesManagedBdStoreContract(cityPath, cfg.Rigs)
}

func initConfigForBdTooling(cityPath string) (*config.City, bool) {
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return nil, false
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, false
	}
	if _, err := config.ApplySiteBindings(fsys.OSFS{}, cityPath, cfg); err != nil {
		return nil, false
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	return cfg, true
}

// depVersionInRange checks one `<binary> version` line against a floor and an
// optional exclusive ceiling. found is empty when the version could not be
// parsed, which never refuses. reason explains a refusal.
func depVersionInRange(binary, line, minVersion, maxExclusive string) (found string, ok bool, reason string) {
	if binary == "dolt" {
		info, err := doltversion.CheckFinalMinimum(line, minVersion)
		if errors.Is(err, doltversion.ErrPreRelease) || errors.Is(err, doltversion.ErrBelowMinimum) {
			return info.Raw, false, fmt.Sprintf("need v%s+", minVersion)
		}
		if err != nil {
			return "", true, ""
		}
		return info.Raw, true, ""
	}
	v := classifyVersionLineInRange(line, minVersion, maxExclusive)
	if !v.Parsed {
		return "", true, ""
	}
	if v.Supported() {
		return v.Version, true, ""
	}
	if maxExclusive == "" {
		return v.Version, false, fmt.Sprintf("need v%s+", minVersion)
	}
	return v.Version, false, supportedRangeText(binary, minVersion, maxExclusive)
}

func parseDepVersionLine(line string) string {
	// Patterns: "dolt version 1.86.1", "bd version 1.0.0 (3ac028bf: ...)"
	for _, field := range strings.Fields(line) {
		if len(field) > 0 && field[0] >= '0' && field[0] <= '9' && strings.Contains(field, ".") {
			return field
		}
	}
	return ""
}

// compareVersions compares two dot-separated version strings.
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
func compareVersions(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		var ai, bi int
		if i < len(aParts) {
			_, _ = fmt.Sscanf(aParts[i], "%d", &ai)
		}
		if i < len(bParts) {
			_, _ = fmt.Sscanf(bParts[i], "%d", &bi)
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	return 0
}
