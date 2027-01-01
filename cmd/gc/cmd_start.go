package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/overlay"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/warmup"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/workspacesvc"
	"github.com/spf13/cobra"
)

func startupSessionName(cityName, agentName, sessionTemplate string) string {
	return agent.SessionNameFor(cityName, agentName, sessionTemplate)
}

func standaloneBuildAgentsFnWithSessionBeads(
	cityName, cityPath string,
	beaconTime time.Time,
	stderr io.Writer,
) func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
	return func(
		c *config.City,
		currentSP runtime.Provider,
		store beads.Store,
		rigStores map[string]beads.Store,
		sessionBeads *sessionBeadSnapshot,
		trace *sessionReconcilerTraceCycle,
	) DesiredStateResult {
		return buildDesiredStateWithSessionBeadsAt(
			cityName,
			cityPath,
			beaconTime,
			time.Now(),
			c,
			currentSP,
			store,
			rigStores,
			sessionBeads,
			trace,
			stderr,
		)
	}
}

// computeSuspendedNames builds a set of session names for agents marked
// suspended in the config or runtime state, or belonging to suspended
// rigs. Also includes all agents when the city itself is suspended.
// Used by the reconciler to distinguish suspended agents from true
// orphans during Phase 2 cleanup.
func computeSuspendedNames(cfg *config.City, cityName, cityPath string) map[string]bool {
	citySt, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
	suspState, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
	return computeSuspendedNamesWith(cfg, cityName, cityPath, citySt, suspState)
}

func computeSuspendedNamesWith(cfg *config.City, cityName, cityPath string, citySt suspensionstate.State, suspState suspensionstate.State) map[string]bool {
	names := make(map[string]bool)
	st := cfg.Workspace.SessionTemplate

	// City-level suspend (runtime override ∪ workspace.suspended_on_start):
	// every agent is effectively suspended.
	if effectiveCitySuspended(cfg, citySt) {
		for _, a := range cfg.Agents {
			names[startupSessionName(cityName, a.QualifiedName(), st)] = true
		}
		return names
	}

	// Individually suspended agents.
	for _, a := range cfg.Agents {
		if a.Suspended {
			qn := a.QualifiedName()
			names[startupSessionName(cityName, qn, st)] = true
		}
	}
	// Agents in effectively-suspended rigs.
	suspNames := buildEffectiveSuspendedRigNames(cfg, suspState)
	if len(suspNames) > 0 {
		suspendedRigPaths := make(map[string]bool)
		for _, r := range cfg.Rigs {
			if suspNames[r.Name] {
				suspendedRigPaths[filepath.Clean(r.Path)] = true
			}
		}
		for _, a := range cfg.Agents {
			if a.Suspended || a.Dir == "" {
				continue // Already counted or no rig scope.
			}
			rigName := configuredRigName(cityPath, &a, cfg.Rigs)
			if rigName != "" && suspendedRigPaths[filepath.Clean(rigRootForName(rigName, cfg.Rigs))] {
				names[startupSessionName(cityName, a.QualifiedName(), st)] = true
			}
		}
	}
	return names
}

// computePoolSessions builds the set of ALL possible pool session names
// (1..max for bounded pools, currently running for unlimited) for every
// multi-instance pool agent in the config, mapped to the pool's drain
// timeout. Used to distinguish excess pool members (drain) from true orphans
// (kill) during reconciliation, and to enforce drain timeouts.
func computePoolSessions(cfg *config.City, cityName, _ string, sp runtime.Provider) map[string]time.Duration {
	ps := make(map[string]time.Duration)
	st := cfg.Workspace.SessionTemplate
	for _, a := range cfg.Agents {
		sp0 := scaleParamsFor(&a)
		if !a.SupportsInstanceExpansion() {
			continue
		}
		timeout := a.DrainTimeoutDuration()
		for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, st, sp) {
			ps[startupSessionName(cityName, qualifiedInstance, st)] = timeout
		}
	}
	return ps
}

// poolDeathInfo holds the pre-expanded on_death command and working
// directory for a pool instance.
type poolDeathInfo struct {
	Command string            // on_death shell command pre-expanded for the instance
	Dir     string            // working directory for bd commands
	Env     map[string]string // canonical runtime env for the agent scope
}

// computePoolDeathHandlers builds a map from session name to death handler
// for every pool instance (static for bounded pools, currently running for
// unlimited). Used to detect and handle pool deaths.
func computePoolDeathHandlers(cfg *config.City, cityName, cityPath string, sp runtime.Provider, stderr io.Writer) map[string]poolDeathInfo {
	handlers := make(map[string]poolDeathInfo)
	st := cfg.Workspace.SessionTemplate
	for _, a := range cfg.Agents {
		sp0 := scaleParamsFor(&a)
		if !a.SupportsInstanceExpansion() {
			continue
		}
		agentEnv, err := controllerQueryRuntimeEnv(cityPath, cfg, &a)
		if err != nil {
			fmt.Fprintf(stderr, "on_death %s env: %v\n", a.QualifiedName(), err) //nolint:errcheck // best-effort stderr
			continue
		}
		reported := false
		for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, st, sp) {
			_, instanceName := config.ParseQualifiedName(qualifiedInstance)
			instance := deepCopyAgent(&a, instanceName, a.Dir)
			cmd := instance.EffectiveOnDeathFor(config.QueryTopology{Beads: cfg.Beads})
			if cmd == "" {
				continue
			}
			cmd = expandAgentCommandTemplate(cityPath, cityName, &instance, cfg.Rigs, "on_death", cmd, stderr)
			if a.OnDeathIsGenerated() {
				if reason := generatedHookUnavailable(cmd); reason != "" {
					if stderr != nil && !reported {
						fmt.Fprintf(stderr, "on_death %s: not run: %s\n", a.QualifiedName(), reason) //nolint:errcheck // best-effort stderr
					}
					reported = true
					continue
				}
			}
			dir := agentCommandDir(cityPath, &a, cfg.Rigs)
			sn := startupSessionName(cityName, qualifiedInstance, st)
			handlers[sn] = poolDeathInfo{Command: cmd, Dir: dir, Env: agentEnv}
		}
	}
	return handlers
}

// extraConfigFiles holds paths from -f flags for CLI-level file layering.
var extraConfigFiles []string

// strictMode promotes composition collision warnings to errors.
// Defaults to true; use --no-strict to disable.
var strictMode bool

// noStrictMode disables strict config checking (opt-out).
var noStrictMode bool

// dryRunMode previews what agents would start without actually starting them.
var dryRunMode bool

// noAutoRestartMode opts out of `gc start`'s supervisor auto-restart on
// drift. When set, drift is detected and reported but the operator must
// restart the supervisor manually. Honors the design's exit-1 contract
// so CI scripts can pin "supervisor is on the build I just produced."
var noAutoRestartMode bool

// allowSupervisorRestart is the --allow-supervisor-restart flag shared by
// `gc start` and `gc restart`: it lets the command restart the shared
// machine-wide supervisor while that supervisor also serves other registered
// cities. It never overrides --dry-run, --no-auto-restart or any city's
// [daemon].auto_restart_on_drift kill switch.
var allowSupervisorRestart bool

const allowSupervisorRestartFlag = "allow-supervisor-restart"

// startVerboseMode disables gc start warning deduplication.
var startVerboseMode bool

// buildIdleTracker creates an idleTracker from the config, populating
// timeouts for agents that have idle_timeout set. Returns nil if no
// agents use idle timeout (disabled).
//
// Two registration paths, complementary rather than exclusive:
//   - Per-session-name registration via discoverPoolInstances covers stable
//     identities known at startup: configured named sessions, canonical
//     singleton pool members, namepool members ("furiosa"), and any
//     currently-running stale "{name}-N" suffixes a previous pool layout
//     left behind. Tests assert these exact keys, and the reconciler still
//     hits them via the per-name lookup.
//   - Per-template registration covers ephemeral pool agents whose runtime
//     session names are minted from bead IDs at sling time
//     (e.g. "local-core__builder-fm-abc123") and never match anything a
//     static enumeration could produce. checkIdle falls back to the
//     template lookup when the per-name lookup misses, so canonical and
//     namepool members keep their per-name hit while bead-derived names
//     pick up the template's timeout.
//
// The tracker also carries the progress-stall content anchor, so it is built
// whenever a progress or claim-holder stall timeout is set, even with no
// idle_timeout registered.
func buildIdleTracker(cfg *config.City, cityName, _ string, sp runtime.Provider) idleTracker {
	stall := cfg.Session.ProgressStallTimeoutDuration() > 0 || cfg.Session.ClaimHolderStallTimeoutDuration() > 0
	var hasAny bool
	st := cfg.Workspace.SessionTemplate
	for _, a := range cfg.Agents {
		if a.IdleTimeoutDuration() > 0 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		if !stall {
			return nil
		}
		return newIdleTracker()
	}
	it := newIdleTracker()
	var registeredAny bool
	for _, a := range cfg.Agents {
		timeout := a.IdleTimeoutDuration()
		if timeout <= 0 {
			continue
		}
		named := config.FindNamedSession(cfg, a.QualifiedName())
		namedAlways := named != nil && named.ModeOrDefault() == "always"
		if named != nil {
			// Configured named sessions own the canonical runtime session for
			// direct configured identities. mode="always" must never be subject
			// to idle timeout.
			namedSessionName := config.NamedSessionRuntimeName(cityName, cfg.Workspace, named.QualifiedName())
			if !namedAlways {
				it.setTimeout(namedSessionName, timeout)
				registeredAny = true
			} else {
				it.exemptTemplateFallbackForSession(namedSessionName)
			}
			if !a.SupportsInstanceExpansion() {
				continue
			}
			// Hybrid named-and-pool: fall through to the pool registrations
			// below so any non-named members of the pool still pick up a
			// timeout. The named identity's registration above takes
			// precedence in checkIdle's per-name lookup.
		}
		if a.SupportsInstanceExpansion() {
			// Per-name registration for stable instance identities.
			// discoverPoolInstances returns canonical / namepool / live-stale
			// names. For bounded non-namepool pools it also returns static
			// "{name}-N" slot names — those won't match runtime bead-derived
			// names, but registering them is harmless and keeps the existing
			// canonical-singleton and namepool tests asserting the right keys.
			sp0 := scaleParamsFor(&a)
			for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, st, sp) {
				sn := startupSessionName(cityName, qualifiedInstance, st)
				it.setTimeout(sn, timeout)
				registeredAny = true
			}
			// Per-template fallback so bead-derived runtime names for pool
			// agents still pick up this timeout via checkIdle's template
			// lookup. Always-mode named sessions sharing this template are
			// exempted per runtime name below; they must not suppress idle
			// timeout for unnamed pool siblings.
			if a.SupportsGenericEphemeralSessions() {
				template := lifecycleTemplateFallbackKey(a)
				it.setTimeoutForTemplate(template, timeout)
				exemptAlwaysNamedTemplateFallbacks(cfg, cityName, template, it.exemptTemplateFallbackForSession)
				registeredAny = true
			}
			continue
		}
		sn := startupSessionName(cityName, a.QualifiedName(), st)
		it.setTimeout(sn, timeout)
		registeredAny = true
	}
	if !registeredAny && !stall {
		return nil
	}
	return it
}

// buildMaxSessionAgeTracker creates a maxSessionAgeTracker from the config,
// registering threshold + jitter for every agent that has max_session_age
// set. Returns nil when no agent uses the feature (disabled, no-op).
// Mirrors buildIdleTracker so the set of session names registered matches
// what the reconciler observes.
func buildMaxSessionAgeTracker(cfg *config.City, cityName string, sp runtime.Provider) maxSessionAgeTracker {
	var hasAny bool
	st := cfg.Workspace.SessionTemplate
	for _, a := range cfg.Agents {
		if a.MaxSessionAgeDuration() > 0 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return nil
	}
	tr := newMaxSessionAgeTracker()
	var registeredAny bool
	for _, a := range cfg.Agents {
		maxAge := a.MaxSessionAgeDuration()
		if maxAge <= 0 {
			continue
		}
		jitter := a.MaxSessionAgeJitterDuration()
		named := config.FindNamedSession(cfg, a.QualifiedName())
		namedAlways := named != nil && named.ModeOrDefault() == "always"
		if named != nil {
			namedSessionName := config.NamedSessionRuntimeName(cityName, cfg.Workspace, named.QualifiedName())
			if !namedAlways {
				tr.setConfig(namedSessionName, maxAge, jitter)
				registeredAny = true
			} else {
				tr.exemptTemplateFallbackForSession(namedSessionName)
			}
			if !a.SupportsInstanceExpansion() {
				continue
			}
		}
		if a.SupportsInstanceExpansion() {
			sp0 := scaleParamsFor(&a)
			for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, st, sp) {
				sn := startupSessionName(cityName, qualifiedInstance, st)
				tr.setConfig(sn, maxAge, jitter)
				registeredAny = true
			}
			if a.SupportsGenericEphemeralSessions() {
				template := lifecycleTemplateFallbackKey(a)
				tr.setConfigForTemplate(template, maxAge, jitter)
				exemptAlwaysNamedTemplateFallbacks(cfg, cityName, template, tr.exemptTemplateFallbackForSession)
				registeredAny = true
			}
			continue
		}
		sn := startupSessionName(cityName, a.QualifiedName(), st)
		tr.setConfig(sn, maxAge, jitter)
		registeredAny = true
	}
	if !registeredAny {
		return nil
	}
	return tr
}

// buildAssignedWorkDeferTracker creates an assignedWorkDeferTracker from the
// config, registering a consecutive-defer limit override for every agent
// that has assigned_work_defer_limit set. Unlike buildIdleTracker /
// buildMaxSessionAgeTracker, this always returns a non-nil tracker: the
// backstop (ga-nllza6) must stay live even when no agent configures an
// override, falling back to defaultAssignedWorkDeferLimit for any session
// with no direct or template registration. Mirrors buildIdleTracker's
// registration-loop shape so the set of session names registered matches
// what the reconciler observes.
func buildAssignedWorkDeferTracker(cfg *config.City, cityName string, sp runtime.Provider) assignedWorkDeferTracker {
	tr := newAssignedWorkDeferTracker()
	st := cfg.Workspace.SessionTemplate
	for _, a := range cfg.Agents {
		if a.AssignedWorkDeferLimit == nil {
			continue
		}
		limit := *a.AssignedWorkDeferLimit
		named := config.FindNamedSession(cfg, a.QualifiedName())
		namedAlways := named != nil && named.ModeOrDefault() == "always"
		if named != nil {
			namedSessionName := config.NamedSessionRuntimeName(cityName, cfg.Workspace, named.QualifiedName())
			if !namedAlways {
				tr.setLimit(namedSessionName, limit)
			} else {
				tr.exemptTemplateFallbackForSession(namedSessionName)
			}
			if !a.SupportsInstanceExpansion() {
				continue
			}
		}
		if a.SupportsInstanceExpansion() {
			sp0 := scaleParamsFor(&a)
			for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, st, sp) {
				sn := startupSessionName(cityName, qualifiedInstance, st)
				tr.setLimit(sn, limit)
			}
			if a.SupportsGenericEphemeralSessions() {
				template := lifecycleTemplateFallbackKey(a)
				tr.setLimitForTemplate(template, limit)
				exemptAlwaysNamedTemplateFallbacks(cfg, cityName, template, tr.exemptTemplateFallbackForSession)
			}
			continue
		}
		sn := startupSessionName(cityName, a.QualifiedName(), st)
		tr.setLimit(sn, limit)
	}
	return tr
}

func lifecycleTemplateFallbackKey(a config.Agent) string {
	return a.QualifiedName()
}

func exemptAlwaysNamedTemplateFallbacks(cfg *config.City, cityName, template string, exempt func(string)) {
	if cfg == nil || template == "" || exempt == nil {
		return
	}
	for i := range cfg.NamedSessions {
		named := &cfg.NamedSessions[i]
		if named.ModeOrDefault() != "always" || named.TemplateQualifiedName() != template {
			continue
		}
		exempt(config.NamedSessionRuntimeName(cityName, cfg.Workspace, named.QualifiedName()))
	}
}

func newStartCmd(stdout, stderr io.Writer) *cobra.Command {
	var foregroundMode bool
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "start [path|name]",
		Short: "Start the city under the machine-wide supervisor",
		Long: `Start the city under the machine-wide supervisor.

Requires an existing city bootstrapped by "gc init". Fetches remote
packs as needed, registers the city with the machine-wide supervisor,
ensures the supervisor is running, and triggers immediate reconciliation.
Use "gc supervisor run" for foreground operation.`,
		Example: `  gc start
  gc start ~/my-city
  gc start --dry-run
  gc supervisor run`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeCityNames,
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOut && (foregroundMode || dryRunMode) {
				fmt.Fprintln(stderr, "gc start: --json is only supported for supervisor-managed start") //nolint:errcheck // best-effort stderr
				return errExit
			}
			if err := checkSymlinksOrSafeGit("start", symlinkProbe, junctionGitCheck, stderr); err != nil {
				return err
			}
			if doStartJSON(args, foregroundMode, jsonOut, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&foregroundMode, "foreground", false,
		"run the legacy per-city controller loop")
	cmd.Flags().BoolVar(&foregroundMode, "controller", false,
		"alias for --foreground")
	cmd.Flags().MarkHidden("foreground") //nolint:errcheck // flag always exists
	cmd.Flags().MarkHidden("controller") //nolint:errcheck // flag always exists
	cmd.Flags().StringArrayVarP(&extraConfigFiles, "file", "f", nil,
		"additional config files to layer (can be repeated)")
	cmd.Flags().BoolVar(&noStrictMode, "no-strict", false,
		"disable strict config collision checking (strict is on by default)")
	cmd.Flags().MarkHidden("file")      //nolint:errcheck // flag always exists
	cmd.Flags().MarkHidden("no-strict") //nolint:errcheck // flag always exists
	cmd.Flags().BoolVarP(&dryRunMode, "dry-run", "n", false,
		"preview the agents that would start and the MCP config, skill links, and .gitignore entries gc would write, without starting or writing them")
	cmd.Flags().BoolVar(&noAutoRestartMode, "no-auto-restart", false,
		"detect supervisor binary drift but do not auto-restart; exits non-zero on drift")
	cmd.Flags().BoolVar(&allowSupervisorMismatch, allowSupervisorMismatchFlag, false,
		"start even when the running supervisor is a different gc installation than this binary")
	cmd.Flags().BoolVar(&allowSupervisorRestart, allowSupervisorRestartFlag, false,
		"allow restarting the shared supervisor even when it also runs other registered cities (cycles them)")
	cmd.Flags().BoolVar(&startVerboseMode, "verbose", false,
		"disable warning deduplication and print every supervisor warning")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL summary")
	return cmd
}

func doStart(args []string, controllerMode bool, stdout, stderr io.Writer) int {
	return doStartWithNameOverrideAndSummary(args, controllerMode, stdout, stderr, "")
}

func doStartJSON(args []string, controllerMode bool, jsonOut bool, stdout, stderr io.Writer) int {
	if !jsonOut {
		return doStart(args, controllerMode, stdout, stderr)
	}
	return doStartWithNameOverrideJSON(args, controllerMode, stdout, stderr, "", true)
}

func doStartWithNameOverride(args []string, controllerMode bool, stdout, stderr io.Writer, nameOverride string) int {
	return doStartWithNameOverrideRaw(args, controllerMode, stdout, stderr, nameOverride)
}

func doStartWithNameOverrideAndSummary(args []string, controllerMode bool, stdout, stderr io.Writer, nameOverride string) int {
	if controllerMode {
		code := doStartWithNameOverrideRaw(args, controllerMode, stdout, stderr, nameOverride)
		writeStartSummary(stderr, startSummary{
			PID:      currentSupervisorPID(),
			Binary:   startSummaryBinaryPath(),
			Build:    shortBuildHash(),
			Drift:    "unknown",
			Warnings: 0,
			Fatal:    "",
		})
		return code
	}
	proxy := newStartOutputProxy(stderr, startOutputProxyOptions{
		Verbose: startVerboseMode,
		TTY:     startOutputIsTerminal(stderr),
	})
	code := doStartWithNameOverrideRaw(args, controllerMode, stdout, proxy, nameOverride)
	fatal := ""
	if code != 0 {
		fatal = proxy.deriveFatalFromRecords()
		proxy.SetFatal(fatal)
	}
	if err := proxy.Flush(); err != nil && stderr != nil {
		fmt.Fprintf(stderr, "gc start: flushing output: %v\n", err) //nolint:errcheck // best-effort stderr
	}
	writeStartSummary(stderr, startSummary{
		PID:      currentSupervisorPID(),
		Binary:   startSummaryBinaryPath(),
		Build:    shortBuildHash(),
		Drift:    "unknown",
		Warnings: proxy.WarningCount(),
		Fatal:    fatalSummaryCause(fatal),
	})
	return code
}

func doStartWithNameOverrideRaw(args []string, controllerMode bool, stdout, stderr io.Writer, nameOverride string) int {
	return doStartWithNameOverrideJSON(args, controllerMode, stdout, stderr, nameOverride, false)
}

func doStartWithNameOverrideJSON(args []string, controllerMode bool, stdout, stderr io.Writer, nameOverride string, jsonOut bool) int {
	// --foreground / --controller bypass the supervisor entirely (legacy
	// standalone reconciler). No drift to check.
	if controllerMode {
		return doStartStandalone(args, controllerMode, stdout, stderr)
	}

	dir, err := resolveStartDir(args)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	cityPath, err := requireBootstrappedCity(dir)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Flag validation runs before any drift side effects so a malformed
	// invocation (e.g. `gc start --file=foo`) fails fast without
	// triggering a supervisor restart.
	if len(extraConfigFiles) > 0 || noStrictMode {
		fmt.Fprintln(stderr, "gc start: --file and --no-strict only apply to the legacy standalone controller; use --foreground or remove those flags") //nolint:errcheck // best-effort stderr
		return 1
	}

	// Drift detection runs against any already-running supervisor before
	// we hand work to it. When no supervisor is running the check is a
	// no-op (registration spawns a fresh one).
	driftStdout := stdout
	if jsonOut {
		driftStdout = stderr
	}
	// A supervisor running a different gc installation cannot be fixed by
	// the drift auto-restart (it would relaunch that other binary), so it is
	// checked first. --dry-run only previews, so it warns instead.
	skipDriftCheck := false
	if dryRunMode {
		warnSupervisorBinaryMismatch("gc start", stderr)
	} else {
		proceed, acceptedDifferentInstall := checkSupervisorBinaryBeforeRegister("gc start", stderr, false)
		if !proceed {
			return 1
		}
		skipDriftCheck = acceptedDifferentInstall
	}
	if !skipDriftCheck {
		if exitCode, cont := runStartDriftCheck(cityPath, driftStdout, stderr); !cont {
			return exitCode
		}
	}

	// --dry-run routes to the standalone preview path *after* the drift
	// check, so operators get a Supervisor: identity line and any drift
	// report even in preview mode.
	if dryRunMode {
		return doStartStandalone(args, controllerMode, stdout, stderr)
	}

	if err := ensureCityScaffold(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc start: runtime scaffold: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if missing := checkHardDependencies(cityPath); len(missing) > 0 {
		fmt.Fprintf(stderr, "gc start: missing required dependencies:\n\n") //nolint:errcheck // best-effort stderr
		for _, dep := range missing {
			fmt.Fprintf(stderr, "  - %s", dep.name) //nolint:errcheck // best-effort stderr
			if dep.installHint != "" {
				fmt.Fprintf(stderr, "\n    Install: %s", dep.installHint) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintln(stderr) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr)                                                               //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "gc start: install the missing dependencies, then try again") //nolint:errcheck // best-effort stderr
		return 1
	}
	if status := checkDoltAuthorIdentity(cityPath); status.blocked() {
		printDoltAuthorIdentityBlock(stderr, "gc start", status)
		return 1
	}
	if w := startBdBatchFileWarning(cityPath); w != "" {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
	startStdout := stdout
	if jsonOut {
		startStdout = io.Discard
	}
	code := registerCityWithSupervisorNamed(cityPath, nameOverride, startStdout, stderr, "gc start", true)
	// The supervisor ran the bead lifecycle, so its notices for databases left
	// for an operator to migrate went to its log; repeat them here, whether
	// or not the city came up (a city store the pinned bd cannot open is one
	// way it does not).
	printBdSchemaStartWarnings(cityPath, stderr)
	// The supervisor's shared bead store warnings went to its log too; a
	// refusal is already the start's error, but the warnings are repeated
	// here.
	printSharedStoreStartWarnings(cityPath, stderr)
	if code != 0 {
		return code
	}
	warnStage1MCPSkips(cityPath, exec.LookPath, stderr)
	// After registration, so the first start's pack setup has run and the
	// client-side load sees the same config the supervisor does.
	printRigFederationStartWarnings(cityPath, stderr)
	if jsonOut {
		cityName := nameOverride
		if entry, registered, err := registeredCityEntry(cityPath); err == nil && registered {
			cityName = entry.EffectiveName()
		}
		if err := writeLifecycleActionJSON(stdout, lifecycleActionJSON{
			Command:  "start",
			Action:   "start",
			Message:  "City started under supervisor.",
			CityName: cityName,
			CityPath: cityPath,
		}); err != nil {
			fmt.Fprintf(stderr, "gc start: writing JSON result: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprintln(stdout, "City started under supervisor.") //nolint:errcheck // best-effort stdout
	return 0
}

// printRigFederationStartWarnings tells the operator running `gc start` that a
// guarded rig is not protected by this build. The supervisor that runs the
// city logs the same warning, but only to its own log, so the client loads the
// config itself. It is best effort: a config that does not load here is
// reported by the supervisor's own load.
func printRigFederationStartWarnings(cityPath string, stderr io.Writer) {
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"), io.Discard)
	if err != nil {
		return
	}
	for _, w := range config.RigFederationWarnings(cfg.Rigs) {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
}

// printSharedStoreStartWarnings writes gc start's warnings from the shared
// bead store check the supervisor ran for this city: a rig another live city
// shares under another name, a live copy of this city, and a store the check
// could not read. A conflict is left out: it refused the start, whose error
// says so. A config that does not load says nothing here; the start reports
// it.
func printSharedStoreStartWarnings(cityPath string, stderr io.Writer) {
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"), io.Discard)
	if err != nil {
		return
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	cityName := loadedCityName(cfg, cityPath)
	self, warning := sharedStoreSelfOrWarning(cityPath, cityName)
	if warning != "" {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", warning) //nolint:errcheck // best-effort stderr
		return
	}
	now := time.Now()
	report := collectSharedStoreReport(self, cityPresenceCheckTargets(cityPath, cfg), openPresenceCheckStore(cityPath, cfg), now)
	report.conflicts = nil
	warnings, _ := judgeSharedStoreReport(cityName, report, now, sharedStoreStart, false)
	for _, w := range warnings {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
}

// printBdSchemaStartWarnings writes gc start's warning for each bd database
// whose schema differs from the linked beads library's (bdSchemaNotices). A
// config that does not load says nothing here; the start reports it.
func printBdSchemaStartWarnings(cityPath string, stderr io.Writer) {
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"), io.Discard)
	if err != nil {
		return
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	writeBdSchemaNotices(stderr, "gc start: warning: ", bdSchemaNoticesFor(cityPath, cfg))
}

// resolveStartDir resolves the city directory for start/restart. The
// no-argument case deliberately keeps the plain cwd fallback rather than
// routing through resolveImplicitCWD: start and restart cannot bootstrap
// anything. Every caller feeds this into requireBootstrappedCity, which walks
// up for an existing city.toml/.gc and errors before any side effect when
// there is none, so an unattended no-path invocation in an arbitrary checkout
// fails loudly instead of leaving state behind. The implicit-cwd guard is for
// the entry points that create state — see resolveImplicitCWD.
func resolveStartDir(args []string) (string, error) {
	switch {
	case len(args) > 0:
		return resolveStartDirRef(args[0])
	case cityFlag != "":
		return resolveStartDirRef(cityFlag)
	default:
		return os.Getwd()
	}
}

// resolveStartDirRef resolves a name-or-path start/restart reference to a
// directory that requireBootstrappedCity can turn into a bootstrapped city. A
// name-shaped reference is routed through the shared name resolver (the same
// rig-aware path used by resolveCommandContext and resolveStopCityPath) so a
// slashless local rig directory such as "frontend" resolves to its owning city
// instead of failing as an unknown city name. Path-shaped references keep the
// original filepath.Abs behavior, leaving city validation to
// requireBootstrappedCity.
func resolveStartDirRef(ref string) (string, error) {
	if classifyCityRef(ref) == cityRefName {
		ctx, err := resolveCityNameContext(ref, resolveContextFromPath)
		if err != nil {
			return "", err
		}
		return ctx.CityPath, nil
	}
	return filepath.Abs(ref)
}

func requireBootstrappedCity(dir string) (string, error) {
	ctx, err := resolveContextFromPath(dir)
	if isControlPlaneDescriptorError(err) {
		// The city is there; its descriptor is what is wrong, so gc init is
		// not the remedy.
		return "", err
	}
	if err != nil {
		absDir, absErr := filepath.Abs(dir)
		if absErr == nil {
			return "", fmt.Errorf("%w; run \"gc init %s\" first", err, absDir)
		}
		return "", fmt.Errorf("%w; run \"gc init\" first", err)
	}
	cityPath := ctx.CityPath
	if !citylayout.HasRuntimeRoot(cityPath) {
		return "", fmt.Errorf("city runtime not bootstrapped at %s; run \"gc init %s\" first", cityPath, cityPath)
	}
	// Starting or restarting a city constructs its controller, which a worker
	// site's box never runs: the city is the remote controller's.
	if err := refuseControllerOnWorkerSite(cityPath); err != nil {
		return "", err
	}
	return cityPath, nil
}

// doStartStandalone boots an existing city in the legacy per-city mode.
// If a path is given, operates there; otherwise uses cwd. When controllerMode
// is true, enters a persistent reconciliation loop instead of one-shot start.
func doStartStandalone(args []string, controllerMode bool, stdout, stderr io.Writer) int {
	// Strict mode is on by default; --no-strict disables it.
	strictMode = !noStrictMode

	dir, err := resolveStartDir(args)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	cityPath, err := requireBootstrappedCity(dir)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if controllerMode {
		_, registered, err := registeredCityEntry(cityPath)
		if err != nil {
			fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if registered {
			fmt.Fprintf(stderr, "gc start: city is registered with the supervisor; run \"gc unregister %s\" before using --foreground\n", cityPath) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc start: runtime scaffold: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A foreground start takes the controller lock before it touches the
	// city, and in particular before it starts the bead-store provider. A
	// start that loses the lock (to a running controller, or to gc stop,
	// which holds it while it retires the provider) must not have restarted
	// that provider first. The lock is held from here through the whole
	// controller run and released when this function returns. A dry run
	// never becomes the controller, so it previews without the lock.
	var controllerLock *os.File
	if controllerMode && !dryRunMode {
		controllerLock, err = acquireControllerLock(cityPath)
		if err != nil {
			fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		defer controllerLock.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
	}
	if missing := checkHardDependencies(cityPath); len(missing) > 0 {
		fmt.Fprintf(stderr, "gc start: missing required dependencies:\n\n") //nolint:errcheck // best-effort stderr
		for _, dep := range missing {
			fmt.Fprintf(stderr, "  - %s", dep.name) //nolint:errcheck // best-effort stderr
			if dep.installHint != "" {
				fmt.Fprintf(stderr, "\n    Install: %s", dep.installHint) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintln(stderr) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr)                                                               //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "gc start: install the missing dependencies, then try again") //nolint:errcheck // best-effort stderr
		return 1
	}
	if status := checkDoltAuthorIdentity(cityPath); status.blocked() {
		printDoltAuthorIdentityBlock(stderr, "gc start", status)
		return 1
	}
	if err := ensureLegacyNamedPacksCached(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc start: fetching packs: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, prov, err := loadStartCityConfig(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err)                      //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return 1
	}
	applyFeatureFlags(cfg)
	fatalWarnings, nonFatalWarnings := splitStrictConfigWarnings(prov.Warnings)
	// Strict mode (default) promotes strict-eligible config warnings to errors.
	if strictMode && len(fatalWarnings) > 0 {
		for _, w := range fatalWarnings {
			fmt.Fprintf(stderr, "gc start: strict: %s\n", w) //nolint:errcheck // best-effort stderr
		}
		for _, w := range nonFatalWarnings {
			fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr, "gc start: use --no-strict to disable strict checking") //nolint:errcheck // best-effort stderr
		return 1
	}
	for _, w := range prov.Warnings {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
	// Refuse an inadmissible session_reconciler before any init, so a refused
	// start (including --dry-run) starts no bead store and opens no event log.
	// runController latches again (newControllerWiring) for the mode it runs.
	// The two agree: both read only cfg, which nothing below rewrites,
	// reconcilerModeLookupEnv's GC_SESSION and GC_BEADS_CONDITIONAL_WRITES,
	// which no gc code sets, and an exec runtime's admission handshake,
	// remembered per version of its script (execReadiness); a script
	// rewritten between the two is caught at boot (C0.8).
	mode, err := latchReconcilerMode(cfg, cityPath, reconcilerModeLookupEnv)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// The one-shot reconcile below calls the legacy session reconciler
	// directly, behind no legacySessionEntry guard, so v2 refuses it rather
	// than run legacy session work under a v2 latch. Production never reaches
	// it (A6, F11); --dry-run reconciles nothing.
	if mode == reconcilerV2 && !controllerMode && !dryRunMode {
		fmt.Fprintln(stderr, "gc start: the v2 session reconciler has no one-shot reconcile; run the controller (gc start --foreground) or set session_reconciler = \"legacy\"") //nolint:errcheck // best-effort stderr
		return 1
	}

	cityName := loadedCityName(cfg, cityPath)

	// Validate rigs (prefix collisions, missing fields).
	if err := config.ValidateRigs(cfg.Rigs, config.EffectiveHQPrefix(cfg)); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := config.ValidateRigFederationLayout(cityPath, cfg); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Reserved coordination-class prefixes refuse a split city (its binding
	// mints in that namespace, R10) and stay a non-fatal advisory for a city
	// that relocates nothing.
	if err := config.ReservedPrefixSplitRefusal(cfg); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	for _, w := range config.ReservedPrefixWarnings(cfg.Rigs, config.EffectiveHQPrefix(cfg)) {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
	for _, w := range config.RigFederationWarnings(cfg.Rigs) {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}
	if err := config.ValidateServices(cfg.Services); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := config.ValidateWebhooks(cfg.Webhooks); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := workspacesvc.ValidateRuntimeSupport(cfg.Services); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// --dry-run installs no hooks or overlays; stage-1 skills and MCP report
	// a plan instead of writing (below).
	if !dryRunMode {
		ensureInitArtifacts(cityPath, stderr, "gc start")
	}
	if w := startBdBatchFileWarning(cityPath); w != "" {
		fmt.Fprintf(stderr, "gc start: warning: %s\n", w) //nolint:errcheck // best-effort stderr
	}

	// Resolve rig paths and run the full bead store lifecycle:
	// probe → init+hooks(city) → init+hooks(rigs) → routes.
	resolveRigPaths(cityPath, cfg.Rigs)
	if err := startBeadsLifecycle(cityPath, cityName, cfg, stderr); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err)                      //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return 1
	}

	// Post-startup health check: baseline probe of the beads provider.
	// The gc-beads-bd script's health operation validates server liveness
	// (TCP + query probe). Recovery is attempted on failure.
	if err := healthBeadsProvider(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc start: beads health check: %v\n", err) //nolint:errcheck // best-effort stderr
		// Non-fatal warning — server may recover by the time agents need it.
	}
	// One live city per bead store: refuse while another live city uses one
	// of the city's stores as the same rig, or either city uses it as its city
	// store, before the start's own writes to them (the blocked-flag repair,
	// the controller). --dry-run reads only, and previews the refusal.
	if err := checkSharedBeadStores(cityPath, cityName, cfg, stderr, "gc start"); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// One-shot is_blocked repair after a bd upgrade (beads#7037). Best-effort:
	// it warns and retries on the next start instead of failing this one.
	// --dry-run only previews, so it writes nothing.
	if !dryRunMode {
		startRepairBlockedFlags(cityPath, cfg, stderr, "gc start")
	}

	// Warm-up doctor scan. Fail-open: startup continues regardless of check,
	// mail, or runner failures. --dry-run skips it: a failing check sends
	// mail.
	if !dryRunMode {
		runStartWarmup(cityPath, cfg, controllerLock, stderr)
	}

	// Materialize formula symlinks before agent startup, and prune legacy
	// top-level scripts/ symlinks left by pre-PackV2 runtimes. --dry-run
	// writes neither.
	if !dryRunMode {
		resolveStartFormulas(cityPath, cfg, stderr)
		pruneLegacyConfiguredScripts(cityPath, cfg, func(scope string, err error) {
			fmt.Fprintf(stderr, "gc start: pruning legacy %s scripts: %v\n", scope, err) //nolint:errcheck // best-effort stderr
		})
	}

	// Validate agents.
	if err := config.ValidateAgents(cfg.Agents); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Skill collision validator — hard gate. Two agents sharing a
	// (scope-root, vendor) sink cannot both provide an agent-local
	// skill under the same name; the materialiser below would write
	// conflicting symlinks. Block start so the operator fixes the
	// collision before any half-written sink state lands. Per
	// engdocs/proposals/skill-materialization.md § "Collision
	// validation (startup validator)".
	if err := checkSkillCollisions(cfg, cityPath); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Stage-1 skill materialization — runs for every eligible agent
	// at its scope root before sessions spawn. Non-fatal: per-agent
	// errors are logged inline by runStage1SkillMaterialization
	// itself; it never returns a non-nil error to its caller.
	//
	// Stage-1 MCP projection is a hard gate because it mutates the provider's
	// active runtime config surface. Conflicting shared targets or projection
	// write failures must block startup before sessions launch against stale or
	// ambiguous MCP state.
	//
	// --dry-run writes neither: it reports what both passes would change,
	// and fails where the MCP gate would.
	var stage1Plan []string
	if dryRunMode {
		stage1Plan = planStage1SkillMaterialization(cityPath, cfg, stderr)
		mcpPlan, err := planStage1MCPProjection(cityPath, cfg, exec.LookPath, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		stage1Plan = append(stage1Plan, mcpPlan...)
	} else {
		_ = runStage1SkillMaterialization(cityPath, cfg, stderr)
		if err := runStage1MCPProjection(cityPath, cfg, exec.LookPath, stderr); err != nil {
			fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	// Validate install_agent_hooks (workspace + all agents).
	if ih := cfg.Workspace.InstallAgentHooks; len(ih) > 0 {
		if err := hooks.Validate(ih); err != nil {
			fmt.Fprintf(stderr, "gc start: workspace: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	for _, a := range cfg.Agents {
		if len(a.InstallAgentHooks) > 0 {
			if err := hooks.Validate(a.InstallAgentHooks); err != nil {
				fmt.Fprintf(stderr, "gc start: agent %q: %v\n", a.QualifiedName(), err) //nolint:errcheck // best-effort stderr
				return 1
			}
		}
	}

	// The controller outlives every provider it builds, so its pod informer
	// lives until this function returns.
	_, releaseInformer := leaseK8sPodInformer(controllerMode)
	defer releaseInformer()
	sp, err := newSessionProviderForCity(cfg, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// beaconTime is captured once so the beacon timestamp remains stable
	// across reconcile ticks. Without this, FormatBeacon(time.Now()) would
	// produce a different command string each tick, causing
	// ConfigFingerprint to detect spurious drift and restart all agents.
	beaconTime := time.Now()

	// buildAgents constructs the desired agent list from the given config.
	// Called once for one-shot, or on each tick for controller mode.
	// Pool check commands are re-evaluated each call. Accepts a *config.City
	// parameter so the controller loop can pass freshly-reloaded config.
	buildAgents := func(c *config.City, currentSP runtime.Provider, store beads.Store) DesiredStateResult {
		return buildDesiredState(cityName, cityPath, beaconTime, c, currentSP, store, stderr)
	}
	buildAgentsWithSessionBeads := standaloneBuildAgentsFnWithSessionBeads(cityName, cityPath, beaconTime, stderr)

	recorder := events.Discard
	var eventProv events.Provider // nil when events disabled or FileRecorder fails
	if !dryRunMode {
		fr, frErr := openStandaloneCityEventsRecorder(cityPath, cfg.Events, controllerLock != nil, stderr)
		if frErr == nil {
			recorder = fr
			eventProv = fr
			// Closed before the controller lock is released: Close lets the
			// [events.mirror] copier catch up, so the mirror gets this run's
			// last events, controller.stopped included.
			defer fr.Close() //nolint:errcheck // best-effort at exit
		}
	}

	// Pre-check container images once (fail fast before N serial starts).
	if err := checkAgentImages(sp, cfg.Agents, stderr); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// --dry-run: resolve the agents that would start, without the per-agent
	// work-dir side effects of a real build, and print the preview.
	if dryRunMode {
		agents := buildDesiredStatePreview(cityName, cityPath, beaconTime, cfg, sp, stderr)
		printDryRunPreview(agents.State, cfg, cityName, stage1Plan, stdout)
		return 0
	}

	tomlPath := filepath.Join(cityPath, "city.toml")
	if controllerMode {
		poolSessions := computePoolSessions(cfg, cityName, cityPath, sp)
		poolDeathHandlers := computePoolDeathHandlers(cfg, cityName, cityPath, sp, stderr)
		watchTargets := config.WatchTargets(prov, cfg, cityPath)
		configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)
		return runController(cityPath, controllerLock, tomlPath, cfg, configRev, buildAgents, buildAgentsWithSessionBeads, sp,
			newDrainOps(sp), poolSessions, poolDeathHandlers, watchTargets, defaultConfigDebounce, recorder, eventProv, stdout, stderr)
	}

	// One-shot reconciliation (default): no drain (kill is fine).
	// Create a signal-aware context so Ctrl-C cancels in-flight starts.
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Enforce restrictive permissions on .gc/ and its subdirectories.
	enforceGCPermissions(cityPath, stderr)

	runPoolOnBoot(cfg, cityPath, shellRunHook, stderr)

	var oneShotStore beads.Store
	if store, err := openCityStoreAt(cityPath); err == nil {
		oneShotStore = store

		// Run adoption barrier before sync. The adoption barrier is purely
		// session-class, so route it through the session coordination-class store,
		// the same way the reconcile cascade's session arm routes via sessStore below.
		result, passed := runAdoptionBarrier(cityPath, cliSessionFrontDoor(store, cfg, cityPath), sp, cfg, cityName, clock.Real{}, stderr, false)
		if result.Adopted > 0 {
			fmt.Fprintf(stdout, "Adopted %d running session(s) into bead store.\n", result.Adopted) //nolint:errcheck
		}
		if !passed && result.Skipped > 0 {
			fmt.Fprintf(stderr, "adoption barrier: %d session(s) failed bead creation\n", result.Skipped) //nolint:errcheck
		}
	} else {
		// No persistent store — use in-memory store for one-shot reconciliation.
		// Beads won't be persisted, but the reconciler still manages lifecycle.
		oneShotStore = beads.NewMemStore()
	}
	rigStores := buildStandaloneRigStores(cfg, cityPath, stderr)

	// Route the reconcile cascade's SESSION arm through the session coordination-class
	// store so a [beads.classes.sessions] relocation reaches standalone start the same
	// way it reaches the running controller — "same code path as the daemon"
	// (CityRuntime.buildDesiredState / controlDispatcherTick, city_runtime.go), which
	// passes sessionsBeadStore().Store as the LEADING store of
	// buildDesiredStateWithSessionBeads and to loadSessionBeadSnapshot /
	// syncSessionBeadsWithSnapshotAndRigStores / reconcileSessionBeadsAtPathWithNamedDemand,
	// with rigStores as the per-rig WORK tail. That leading store is
	// agentBuildParams.beadStore (creates/updates session beads) and the
	// collectAllOpenSessionInfos "city" arm; it also still carries the city-work "city"
	// arm (collectAssignedWorkBeadsWithStores / cold-wake scale-check probes) — a dual
	// role the daemon routes to the session store today too, tracked as a shared E2
	// two-store split. Identity to oneShotStore at the single-store backend, so
	// byte-identical today. releaseOrphanedPoolAssignmentsWhenSnapshotsComplete takes
	// both: oneShotStore as the work-class owner fallback and sessStore for its lone
	// liveOpenSessionAssignmentExists session read (ga-g3pf0).
	sessStore := cliSessionStore(oneShotStore, cfg, cityPath)
	// The one-shot pass reads work through the same legs a controller does: the
	// work store it opened, not the sessions store it leads with (censusWorkLeg,
	// mc-3ixn3.16). It registers them for its own run, as a controller does.
	if _, served := registeredResidencyEntry(cityPath); !served && cityPath != "" {
		routes := cliStorageRoutes(cityPath)
		registerResidencyRoutes(cityPath, routes, func() beads.Store { return oneShotStore })
		defer unregisterResidencyRoutes(cityPath, routes)
	}
	// Each pass below reads the work legs afresh, as a controller tick does:
	// a later pass must not decide on an earlier pass's read.
	legs := workLegsFromCensus(cityPath, cfg, cityWorkLegOf(beads.WorkStore{Store: oneShotStore}), rigStores)

	// One-shot bead reconciliation: same code path as the daemon.
	sessionQueryPartial := false
	sessionBeads, err := loadSessionBeadSnapshot(sessStore)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: loading session beads: %v\n", err) //nolint:errcheck
		sessionBeads = nil
		sessionQueryPartial = true
	}
	dsResult := buildDesiredStateWithSessionBeadsAt(
		cityName,
		cityPath,
		beaconTime,
		time.Now(),
		cfg,
		sp,
		sessStore,
		rigStores,
		sessionBeads,
		nil,
		stderr,
	)
	dsResult.SessionQueryPartial = dsResult.SessionQueryPartial || sessionQueryPartial
	ds := dsResult.State
	cfgNames := configuredSessionNamesWithSnapshot(cfg, cityName, sessionBeads)
	_, sessionBeads = syncSessionBeadsWithSnapshotAndRigStores(
		cityPath, beads.SessionStore{Store: sessStore}, newSeatWork(legs), ds, sp, cfgNames, cfg, clock.Real{}, recorder, stderr, true, sessionBeads, nil,
	)

	// Same protection as the daemon tick: wake candidates computed before the
	// release, so the one-shot path cannot reopen work this run is about to wake.
	preWakeCandidates, preWakeCandidateRefs := filterAssignedWorkBeadsForSessionWake(cfg, cityPath, oneShotStore, sessionBeads.OpenInfos(), dsResult.AssignedWorkBeads, dsResult.AssignedWorkStoreRefs)
	if released := releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(oneShotStore, beads.SessionStore{Store: sessStore}, cfg, cityPath, sessionBeads.OpenInfos(), dsResult, rigStores, protectedWakeWorkKeys(preWakeCandidates, preWakeCandidateRefs), nil, nil); len(released) > 0 {
		for _, r := range released {
			fmt.Fprintf(stderr, "released orphaned pool work: %s\n", r.ID) //nolint:errcheck
		}
		// Standalone start has no follow-up patrol tick, so after reopening
		// orphaned pool work we must immediately rebuild demand and sync once
		// more so replacement session beads can be materialized in this run.
		dsResult = buildDesiredStateWithSessionBeadsAt(
			cityName,
			cityPath,
			beaconTime,
			time.Now(),
			cfg,
			sp,
			sessStore,
			rigStores,
			sessionBeads,
			nil,
			stderr,
		)
		ds = dsResult.State
		cfgNames = configuredSessionNamesWithSnapshot(cfg, cityName, sessionBeads)
		_, sessionBeads = syncSessionBeadsWithSnapshotAndRigStores(
			cityPath, beads.SessionStore{Store: sessStore}, newSeatWork(legs), ds, sp, cfgNames, cfg, clock.Real{}, recorder, stderr, true, sessionBeads, nil,
		)
	}

	dt := newDrainTracker()
	openInfos := sessionBeads.OpenInfos()
	poolWorkBeads, poolWorkRefs := filterAssignedWorkBeadsForPoolDemand(cfg, cityPath, oneShotStore, openInfos, dsResult.AssignedWorkBeads, dsResult.AssignedWorkStoreRefs)
	poolDecisionTime := time.Now()
	// The pass's park verdicts, decided once: the pool counts and the
	// reconciler's hold read the same set.
	parked := parkSeatsForResult(cfg, openInfos, dsResult, poolDecisionTime.UTC())
	poolDesired := retainScaleCheckPartialPoolDesired(
		cfg,
		PoolDesiredCounts(computePoolDesiredStatesParkedAt(
			cfg, poolWorkBeads, readyAssignedFlagsForBeads(dsResult.ReadyAssigned, poolWorkBeads, poolWorkRefs), openInfos, dsResult.ScaleCheckCounts, nil, poolDecisionTime, parked, nil)),
		sessionBeads,
		effectivePoolPartialRetentionTemplates(dsResult),
	)
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, dsResult.NamedSessionDemand, cfg)
	awakeAssignedWorkBeads, awakeAssignedStoreRefs, awakeAssignedStores := filterAssignedWorkBeadsForSessionWakeWithStores(cfg, cityPath, oneShotStore, openInfos, dsResult.AssignedWorkBeads, dsResult.AssignedWorkStoreRefs, dsResult.AssignedWorkStores)
	reconcileSessionBeadsAtPathWithNamedDemand(
		sigCtx, cityPath, sessionBeads.OpenForReconcile(), sessionBeads, ds, cfgNames, cfg, sp, sessStore, newSeatWork(legs),
		nil, awakeAssignedWorkBeads, rigStores, nil, dt, nil, poolDesired,
		dsResult.NamedSessionDemand,
		dsResult.NamedSessionRoutedDemand,
		dsResult.snapshotQueryPartial(),
		nil, cityName,
		nil, clock.Real{}, recorder, cfg.Session.StartupTimeoutDuration(), 0,
		stdout, stderr,
		withReadyAssignedFlags(readyAssignedFlagsForBeads(dsResult.ReadyAssigned, awakeAssignedWorkBeads, awakeAssignedStoreRefs)),
		withParkedSeats(parked),
		withAssignedWorkStores(awakeAssignedStores),
	)

	// Post-reconcile sync: update bead state to reflect post-start reality.
	sessionBeads, err = loadSessionBeadSnapshot(sessStore)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: loading session beads: %v\n", err) //nolint:errcheck
		sessionBeads = nil
	}
	dsResult = buildDesiredStateWithSessionBeadsAt(
		cityName,
		cityPath,
		beaconTime,
		time.Now(),
		cfg,
		sp,
		sessStore,
		rigStores,
		sessionBeads,
		nil,
		stderr,
	)
	ds = dsResult.State
	cfgNames = configuredSessionNamesWithSnapshot(cfg, cityName, sessionBeads)
	syncSessionBeadsWithSnapshotAndRigStores(
		cityPath, beads.SessionStore{Store: sessStore}, newSeatWork(legs), ds, sp, cfgNames, cfg, clock.Real{}, recorder, stderr, false, sessionBeads, nil,
	)

	fmt.Fprintln(stdout, "City started.") //nolint:errcheck // best-effort stdout
	return 0
}

func loadStartCityConfig(cityPath string) (*config.City, *config.Provenance, error) {
	return loadCityConfigWithBuiltinPacks(cityPath, extraConfigFiles...)
}

// runStartWarmup runs the warm-up doctor scan of a standalone start. It is
// fail-open: the start continues regardless of check, mail, or runner
// failures. controllerLock is the lock this start holds, or nil.
func runStartWarmup(cityPath string, cfg *config.City, controllerLock *os.File, stderr io.Writer) {
	warmupCityPath := cityPath
	if absCityPath, pathErr := filepath.Abs(warmupCityPath); pathErr == nil {
		warmupCityPath = absCityPath
	}
	skipRigDoltChecks := gcDoltSkip()
	// While this start holds the controller lock no other controller runs;
	// probing the flock would only find this start's own lock.
	warmupControllerRunning := controllerLock == nil && doctor.IsControllerRunning(warmupCityPath)
	warmupChecks := buildDoctorChecks(warmupCityPath, cfg, nil, buildDoctorChecksOpts{
		Stderr:               io.Discard,
		ControllerRunning:    warmupControllerRunning,
		SkipCityDoltCheck:    skipRigDoltChecks || (!scopeUsesManagedBdStoreContract(warmupCityPath, warmupCityPath) && !workspaceNeedsCityDoltCheck(warmupCityPath, cfg)),
		SkipManagedDoltCheck: managedDoltOpsCheckSkip(warmupCityPath, cfg, nil),
		SkipRigDoltChecks:    skipRigDoltChecks,
		SkipStorePreflight:   true,
		Warmup:               true,
	})
	warmupOpts := warmup.WarmupOpts{
		Checks: warmupChecks,
		Mailer: defaultMailProvider(cityPath),
		Stderr: stderr,
	}
	_, _ = warmup.RunWarmupChecks(context.Background(), warmupCityPath, cfg, warmupOpts)
}

// resolveStartFormulas materializes the formula symlinks of the city and each
// rig before agent startup. System formulas/orders arrive via the core
// bootstrap pack. Rigs without formula layers of their own get the city's.
func resolveStartFormulas(cityPath string, cfg *config.City, stderr io.Writer) {
	if len(cfg.FormulaLayers.City) > 0 {
		if err := ResolveFormulas(cityPath, cfg.FormulaLayers.City); err != nil {
			fmt.Fprintf(stderr, "gc start: city formulas: %v\n", err) //nolint:errcheck // best-effort stderr
		}
	}
	for _, r := range cfg.Rigs {
		layers, ok := cfg.FormulaLayers.Rigs[r.Name]
		if !ok || len(layers) == 0 {
			layers = cfg.FormulaLayers.City
		}
		if len(layers) > 0 {
			if err := ResolveFormulas(r.Path, layers); err != nil {
				fmt.Fprintf(stderr, "gc start: rig %q formulas: %v\n", r.Name, err) //nolint:errcheck // best-effort stderr
			}
		}
	}
}

// printDryRunPreview prints what agents would be started without starting them.
// stage1Plan lists what the stage-1 skill and MCP passes would change in the
// city and its rigs; the preview prints it instead of applying it.
func printDryRunPreview(desiredState map[string]TemplateParams, cfg *config.City, cityName string, stage1Plan []string, stdout io.Writer) {
	fmt.Fprintf(stdout, "Dry-run: %d agent(s) would start in city %q\n\n", len(desiredState), cityName) //nolint:errcheck // best-effort stdout

	if len(desiredState) == 0 {
		fmt.Fprintln(stdout, "  (no agents to start)") //nolint:errcheck // best-effort stdout
		fmt.Fprintln(stdout)                           //nolint:errcheck // best-effort stdout
	} else {
		sortedNames := make([]string, 0, len(desiredState))
		for sn := range desiredState {
			sortedNames = append(sortedNames, sn)
		}
		sort.Strings(sortedNames)
		for _, sn := range sortedNames {
			tp := desiredState[sn]
			fmt.Fprintf(stdout, "  %-30s  session=%s\n", tp.DisplayName(), sn) //nolint:errcheck // best-effort stdout
		}

		// Summary by suspension.
		var suspended int
		for _, a := range cfg.Agents {
			if a.Suspended {
				suspended++
			}
		}
		fmt.Fprintln(stdout) //nolint:errcheck // best-effort stdout
		if suspended > 0 {
			fmt.Fprintf(stdout, "  %d agent(s) suspended (not shown above)\n", suspended) //nolint:errcheck // best-effort stdout
		}
	}
	if len(stage1Plan) > 0 {
		fmt.Fprintln(stdout, "Would change in the city and its rigs:") //nolint:errcheck // best-effort stdout
		for _, line := range stage1Plan {
			fmt.Fprintf(stdout, "  %s\n", line) //nolint:errcheck // best-effort stdout
		}
		fmt.Fprintln(stdout) //nolint:errcheck // best-effort stdout
	}
	fmt.Fprintln(stdout, dryRunFooter) //nolint:errcheck // best-effort stdout
}

// dryRunFooter ends a dry run's preview. The preview writes none of the files
// it reports, but it still starts the bead store (initializing a rig store
// that is not yet initialized) to read pool demand, fills the pack cache to
// load the config, and creates the city's runtime directories under .gc/
// (ensureCityScaffold) when they are missing.
const dryRunFooter = "No agents started (--dry-run). Only gc's own state may have been written: the bead store, the pack cache, and .gc/ runtime directories."

// settingsArgs returns "--settings <path>" to append to a Claude command
// if settings.json exists for this city. Uses the absolute city-root path so
// it resolves correctly regardless of the session's working directory. The K8s
// provider remaps city-root references to /workspace automatically.
// Returns empty string for non-Claude providers or if no settings file is present.
//
// Note: this uses Stat-level existence only. It does NOT verify the file is
// readable. Use settingsArgsIfReadable in best-effort fallback paths where
// pointing Claude at an unreadable file would be worse than no --settings.
func settingsArgs(cityPath, providerName string) string {
	if providerName != "claude" {
		return ""
	}
	settingsPath, _ := claudeSettingsSource(cityPath)
	if settingsPath == "" {
		return ""
	}
	return fmt.Sprintf("--settings %q", settingsPath)
}

// settingsArgsIfReadable is the stricter variant used by best-effort fallback
// paths (e.g. buildResumeCommand on projection failure). It returns "--settings
// <path>" only if the discovered file is actually readable — not just present.
// This prevents `gc session attach` from pointing Claude at a 0o000 or
// otherwise-unreadable .gc/settings.json that a failed projection could not
// repair this tick.
func settingsArgsIfReadable(cityPath, providerName string) string {
	if providerName != "claude" {
		return ""
	}
	settingsPath, _ := claudeSettingsSource(cityPath)
	if settingsPath == "" {
		return ""
	}
	if _, err := os.ReadFile(settingsPath); err != nil {
		return ""
	}
	return fmt.Sprintf("--settings %q", settingsPath)
}

func resolvedProviderLaunchFamily(resolved *config.ResolvedProvider) string {
	if resolved == nil {
		return ""
	}
	if family := strings.TrimSpace(resolved.BuiltinAncestor); family != "" {
		return family
	}
	return strings.TrimSpace(resolved.Name)
}

func resolvedProviderFamilyMetadata(resolved *config.ResolvedProvider) string {
	if resolved == nil {
		return ""
	}
	name := strings.TrimSpace(resolved.Name)
	if family := strings.TrimSpace(resolved.BuiltinAncestor); family != "" && family != name {
		return family
	}
	return ""
}

// ensureClaudeSettingsArgs projects managed Claude settings to
// .gc/settings.json (idempotent: no-op when bytes match) and returns the
// "--settings <path>" arg for the resolved Claude command. This is the
// single chokepoint that guarantees every Claude launch path — reconciler
// or session attach/submit — sees the projected file before settingsArgs
// probes for it. Returns empty string and nil error for non-Claude providers.
//
// Returns a non-nil error when projection fails. Strict callers
// (resolveTemplate) should propagate so that a malformed preferred override
// fails loudly at agent creation rather than silently running with stale
// bytes from a prior tick. Best-effort callers (buildResumeCommand) may
// choose to log-and-continue so a `gc session attach` still succeeds when
// projection is transiently broken.
//
// fs may be nil; in that case OSFS is used. stderr may be nil; in that
// case projection errors are only returned, not written.
func ensureClaudeSettingsArgs(fs fsys.FS, cityPath, providerName string, stderr io.Writer) (string, error) {
	if providerName != "claude" || cityPath == "" {
		return "", nil
	}
	if fs == nil {
		fs = fsys.OSFS{}
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if err := hooks.Install(fs, cityPath, cityPath, []string{"claude"}); err != nil {
		fmt.Fprintf(stderr, "claude hooks: %v\n", err) //nolint:errcheck // best-effort stderr
		return "", fmt.Errorf("projecting Claude settings: %w", err)
	}
	return settingsArgs(cityPath, providerName), nil
}

// claudeSettingsArgsReadOnly is ensureClaudeSettingsArgs without the
// projection, for a read-only resolution (AM-N3): it validates the settings
// Install would project and returns the arg a successful projection yields,
// which always points at <city>/.gc/settings.json.
func claudeSettingsArgsReadOnly(fs fsys.FS, cityPath, providerName string) (string, error) {
	if providerName != "claude" || cityPath == "" {
		return "", nil
	}
	if fs == nil {
		fs = fsys.OSFS{}
	}
	if err := hooks.ValidateClaudeSettings(fs, cityPath); err != nil {
		return "", fmt.Errorf("validating Claude settings: %w", err)
	}
	return fmt.Sprintf("--settings %q", filepath.Join(cityPath, ".gc", "settings.json")), nil
}

func claudeSettingsSource(cityPath string) (src, rel string) {
	candidates := []struct {
		src string
		rel string
	}{
		{src: filepath.Join(cityPath, ".gc", "settings.json"), rel: path.Join(".gc", "settings.json")},
		{src: citylayout.ClaudeHookFilePath(cityPath), rel: path.Clean(strings.ReplaceAll(citylayout.ClaudeHookFile, string(filepath.Separator), "/"))},
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate.src); err == nil {
			return candidate.src, candidate.rel
		}
	}
	return "", ""
}

// stageHookFiles adds hook files to the copy_files list so container
// providers (K8s) can stage them into pods. Docker doesn't need this
// (bind-mount), but the extra entries are harmless.
//
// Claude's city-level .gc/settings.json is staged here because settingsArgs
// points --settings at the city-root path. Workdir hook files are included
// only when they match the resolved provider or requested install-hook slots.
//
// installerOwned is the set from installerOwnedHookPaths: the work-dir paths
// hooks.Install writes on the tick. A nil or empty set means no installer owns
// any file, so every hook file keeps its content probe.
func stageHookFiles(copyFiles []runtime.CopyEntry, cityPath, workDir string, hookProviders []string, installerOwned map[string]bool) []runtime.CopyEntry {
	// Compute the relative path from cityPath to workDir so that
	// container-side RelDst places files under the agent's WorkingDir
	// (/workspace/<relWorkDir>/), not always at /workspace/.
	// When workDir == cityPath, relWorkDir is "." and path.Join collapses it.
	relWorkDir := "."
	if workDir != cityPath {
		if r, err := filepath.Rel(cityPath, workDir); err == nil {
			relWorkDir = r
		}
	}

	providerSet := hookProviderSet(hookProviders)
	// workDir-based hooks: gemini, codex, antigravity, opencode, mimocode, copilot, cursor, pi, omp, kimi.
	for _, provider := range orderedWorkDirHookProviders {
		if !providerSet[provider.name] {
			continue
		}
		for _, rel := range provider.relPaths {
			abs := filepath.Join(workDir, rel)
			if _, err := os.Stat(abs); err == nil {
				// A hook file's content enters the fingerprint only when the
				// tick makes it what session start will leave; otherwise
				// presence only. For a gc-managed mergeable file
				// (overlay.IsMergeablePath) that is decided by who writes it
				// on the tick:
				//   - hooks.Install owns it (installerOwned): the tick cannot
				//     stage the overlay there (two writers, hybrid document),
				//     so session-start staging is the first writer after the
				//     fingerprint and re-merges the bundled overlay into it.
				//     Hashing its content makes a session drift once, right
				//     after its own start (ga-d9y4nr, ga-sf1dpe), so it is
				//     path-only (Probed: false); presence still enters the
				//     fingerprint via the CopyFiles entry.
				//   - no installer owns it: the tick stages the overlay into it
				//     before the fingerprint
				//     (materializeProviderOverlaysBeforeFingerprint, #7944),
				//     so the probe sees what session start leaves and a real
				//     overlay edit is still a config change.
				// "The tick stages it" and "the probe is content-hashed" are the
				// same predicate: the tick skips exactly installerOwned mergeable
				// paths.
				probed := !overlay.IsMergeablePath(rel) || !installerOwned[rel]
				var contentHash string
				if probed {
					contentHash = runtime.HashHookSettingsContent(abs, rel)
				}
				copyFiles = append(copyFiles, runtime.CopyEntry{
					Src: abs, RelDst: path.Join(relWorkDir, rel),
					Probed: probed, ContentHash: contentHash,
				})
			}
		}
	}

	// Intentionally do not stage workDir/.claude/skills here. Stage-2 session
	// startup may materialize skills into that path after template resolve,
	// which would invalidate the pre-start CopyFiles hash and force a
	// config-drift drain loop. Skill changes are tracked via
	// FingerprintExtra["skills:*"] entries during template resolution.
	// cityDir-based hooks: claude (.gc/settings.json).
	// Skip if settingsArgs already added it.
	// These are city-root relative, so no relWorkDir prefix needed.
	settingsAbs, settingsRel := claudeSettingsSource(cityPath)
	if settingsAbs != "" {
		alreadyStaged := false
		for _, cf := range copyFiles {
			if cf.RelDst == settingsRel {
				alreadyStaged = true
				break
			}
		}
		if !alreadyStaged {
			// .gc/settings.json uses path-only fingerprinting (Probed: false) so
			// that binary-upgrade rewrites of the managed settings file do not
			// cascade stale-session drains. The legacy hooks/claude.json path is
			// user-authored and uses content hashing. (ga-zfm)
			probed := settingsRel != path.Join(".gc", "settings.json")
			var contentHash string
			if probed {
				contentHash = runtime.HashPathContent(settingsAbs)
			}
			copyFiles = append(copyFiles, runtime.CopyEntry{
				Src: settingsAbs, RelDst: settingsRel,
				Probed: probed, ContentHash: contentHash,
			})
		}
	}
	return copyFiles
}

type workDirHookProvider struct {
	name     string
	relPaths []string
}

var orderedWorkDirHookProviders = []workDirHookProvider{
	{name: "gemini", relPaths: []string{path.Join(".gemini", "settings.json")}},
	{name: "codex", relPaths: []string{path.Join(".codex", "hooks.json")}},
	{name: "antigravity", relPaths: []string{path.Join(".agents", "hooks.json")}},
	{name: "opencode", relPaths: []string{path.Join(".opencode", "plugins", "gascity.js")}},
	{name: "mimocode", relPaths: []string{path.Join(".mimocode", "plugin", "gascity.js")}},
	{name: "copilot", relPaths: []string{
		path.Join(".github", "hooks", "gascity.json"),
		path.Join(".github", "copilot-instructions.md"),
	}},
	{name: "cursor", relPaths: []string{path.Join(".cursor", "hooks.json")}},
	{name: "pi", relPaths: []string{path.Join(".pi", "extensions", "gc-hooks.js")}},
	{name: "omp", relPaths: []string{path.Join(".omp", "hooks", "gc-hook.ts")}},
	{name: "kimi", relPaths: []string{
		path.Join(".kimi", "config.toml"),
		path.Join(".kimi", "hooks", "gascity-session-start.py"),
	}},
}

// installerOwnedHookPaths returns the work-dir-relative paths hooks.Install
// writes for installHooks, resolving each name to its built-in family against
// providers. It is the single definition of "the installer owns this file" for
// both consumers: the tick's overlay staging skips exactly these mergeable
// paths (materializeProviderOverlaysBeforeFingerprint) and stageHookFiles
// fingerprints exactly these mergeable paths by presence only.
func installerOwnedHookPaths(installHooks []string, providers map[string]config.ProviderSpec) map[string]bool {
	return hooks.InstalledWorkDirPaths(installHooks, func(name string) string { return config.BuiltinFamily(name, providers) })
}

func hookFileProvidersForResolved(resolved *config.ResolvedProvider, installHooks []string, providers map[string]config.ProviderSpec) []string {
	var out []string
	appendProvider := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		for _, existing := range out {
			if existing == name {
				return
			}
		}
		out = append(out, name)
	}
	if resolved != nil {
		appendProvider(resolvedProviderLaunchFamily(resolved))
		appendProvider(resolved.Name)
	}
	for _, hook := range installHooks {
		appendProvider(hook)
		appendProvider(config.BuiltinFamily(hook, providers))
	}
	return out
}

func hookProviderSet(providers []string) map[string]bool {
	out := make(map[string]bool, len(providers))
	for _, provider := range providers {
		provider = strings.TrimSpace(provider)
		if provider != "" {
			out[provider] = true
		}
	}
	return out
}

// resolveAgentDirPath returns the absolute filesystem path for an agent dir
// spec. Empty dir defaults to cityPath. Relative paths resolve against
// cityPath. This helper is pure and does not create directories.
func resolveAgentDirPath(cityPath, dir string) string {
	if dir == "" {
		return cityPath
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cityPath, dir)
	}
	return dir
}

// resolveAgentDir returns the absolute working directory for an agent.
// Empty dir defaults to cityPath. Relative paths resolve against cityPath.
// Creates the directory if it doesn't exist.
func resolveAgentDir(cityPath, dir string) (string, error) {
	dir = resolveAgentDirPath(cityPath, dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating agent dir %q: %w", dir, err)
	}
	return dir, nil
}

func sessionSetupContextForAgent(cityPath, cityName, qualifiedName string, a *config.Agent, rigs []config.Rig) SessionSetupContext {
	ctx := workdirutil.PathContextForQualifiedName(cityPath, cityName, qualifiedName, *a, rigs)
	return SessionSetupContext{
		Agent:         qualifiedName,
		AgentBase:     ctx.AgentBase,
		Rig:           ctx.Rig,
		RigRoot:       ctx.RigRoot,
		CityRoot:      cityPath,
		CityName:      cityName,
		DefaultBranch: ctx.DefaultBranch,
	}
}

// resolveConfiguredWorkDirPath resolves an agent's working directory without
// creating it. Pure computations — metadata patch building, dry-run previews,
// display — must use this variant so that resolving a path never mutates the
// filesystem (gc-r9fx). Session-start paths that need the directory to exist
// use resolveConfiguredWorkDir.
func resolveConfiguredWorkDirPath(cityPath, cityName, qualifiedName string, a *config.Agent, rigs []config.Rig) (string, error) {
	return configuredWorkDirPath(cityPath, cityName, qualifiedName, a, rigs, workdirutil.ValidateAncestorWorktreesNotStale)
}

// resolveConfiguredWorkDirPathUnvalidated is resolveConfiguredWorkDirPath
// without the stale-ancestor worktree check, which reads the filesystem: a
// pure path computation for a plan whose effect runs the check before it
// writes the path.
func resolveConfiguredWorkDirPathUnvalidated(cityPath, cityName, qualifiedName string, a *config.Agent, rigs []config.Rig) (string, error) {
	return configuredWorkDirPath(cityPath, cityName, qualifiedName, a, rigs, nil)
}

// configuredWorkDirPath resolves the work dir path, checking it with
// validate when set: only resolveConfiguredWorkDirPath names the check, so a
// pure caller never reaches it.
func configuredWorkDirPath(cityPath, cityName, qualifiedName string, a *config.Agent, rigs []config.Rig, validate func(string) error) (string, error) {
	if a == nil {
		return resolveAgentDirPath(cityPath, ""), nil
	}
	if strings.TrimSpace(qualifiedName) == "" {
		qualifiedName = a.QualifiedName()
	}
	workDir, err := workdirutil.ResolveWorkDirPathStrict(cityPath, cityName, qualifiedName, *a, rigs)
	if err != nil {
		return "", err
	}
	// Guard against spawning into a path whose ancestor has a stale
	// worktree pointer — see gascity#1556. Fails closed before MkdirAll
	// so the operator sees the broken ancestor instead of a structurally
	// orphaned spawn. workDir is already absolute (ResolveWorkDirPathStrict
	// returns through ResolveDirPath), so no further resolution is needed.
	if validate != nil {
		if err := validate(workDir); err != nil {
			return "", err
		}
	}
	return resolveAgentDirPath(cityPath, workDir), nil
}

// resolveConfiguredWorkDir resolves an agent's working directory and creates
// it. Only session-start paths may call this; pure computations use
// resolveConfiguredWorkDirPath.
func resolveConfiguredWorkDir(cityPath, cityName, qualifiedName string, a *config.Agent, rigs []config.Rig) (string, error) {
	dir, err := resolveConfiguredWorkDirPath(cityPath, cityName, qualifiedName, a, rigs)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("creating agent dir %q: %w", dir, err)
	}
	return dir, nil
}

// configuredRigName returns the rig associated with an agent, preferring the
// legacy dir-as-rig convention and falling back to path matching for inline
// configs that point directly at a rig path.
func configuredRigName(cityPath string, a *config.Agent, rigs []config.Rig) string {
	if a == nil || a.Dir == "" {
		return ""
	}
	return workdirutil.ConfiguredRigName(cityPath, *a, rigs)
}

// rigRootForName returns the configured rig root path.
func rigRootForName(rigName string, rigs []config.Rig) string {
	return workdirutil.RigRootForName(rigName, rigs)
}

// agentCommandDir returns the directory used for controller-side shell
// commands such as work_query, scale_check, on_boot, and on_death. These
// commands operate against the canonical rig repository, not an individual
// agent's isolated work_dir.
func agentCommandDir(cityPath string, a *config.Agent, rigs []config.Rig) string {
	if a == nil {
		return cityPath
	}
	if rigName := configuredRigName(cityPath, a, rigs); rigName != "" {
		if rigRoot := rigRootForName(rigName, rigs); rigRoot != "" {
			return resolveAgentDirPath(cityPath, rigRoot)
		}
	}
	if dir, err := resolveAgentDir(cityPath, a.Dir); err == nil {
		return dir
	}
	return resolveAgentDirPath(cityPath, a.Dir)
}

// providerProcessPassthroughEnv returns non-GC process context that provider
// sessions need to start reliably: user/home, provider auth/config, locale,
// XDG, telemetry, and Claude nesting resets.
func providerProcessPassthroughEnv() map[string]string {
	return processenv.ProviderProcessPassthroughEnv()
}

// controllerOnlyEnvKeys is processenv.ControllerOnlyEnvKeys in set form, so the
// GC_ sweep below can skip them by exact name. Derived rather than re-spelled:
// two hand-written lists of the same secret names drift, and a drift here is
// silent.
//
// The skip is what keeps the sweep from undoing the pin.
// providerProcessPassthroughEnv already sets each of these to the empty string,
// and the pin — not an omission — is what withholds them, because the map is an
// overlay on an environment the session already inherits (see
// processenv.ControllerOnlyEnvKeys). These keys are GC_-prefixed, so without the
// skip the sweep would read the controller's real value out of os.Environ() and
// write it straight back over that pin. Unlike GC_DOLT_*, which the comment
// below names as deliberately forwarded so agents reach the same bead store as
// the parent, nothing an agent runs may hold the controller token.
var controllerOnlyEnvKeys = func() map[string]bool {
	keys := make(map[string]bool, len(processenv.ControllerOnlyEnvKeys))
	for _, key := range processenv.ControllerOnlyEnvKeys {
		keys[key] = true
	}
	return keys
}()

// passthroughEnv returns environment variables from the parent process that
// agent sessions should inherit. Agents need PATH to find tools (including gc),
// GC_BEADS/GC_DOLT so they use the same bead store as the parent,
// GC_DOLT_HOST/PORT/USER/PASSWORD so agents can connect to remote Dolt servers,
// and Claude auth/home context so managed sessions can launch reliably under
// shell and supervisor-driven flows. The GC_ sweep covers every gc-owned key
// by name rather than an enumerated list; a non-GC_-prefixed key reaches a
// session only via [workspace.env] (a per-city, always-on declaration) or by
// being named in GC_SUPERVISOR_ENV — the same opt-in that
// supervisorServiceExtraEnv uses to widen the persisted service-file env, so
// one comma-separated list controls both "survives a supervisor restart" and
// "reaches every agent session" instead of requiring two separate,
// independently-maintained allowlists to agree. controllerOnlyEnvKeys is
// checked before either path and cannot be bypassed by an opt-in; those keys
// come back pinned to the empty string rather than absent. The demand-spawn
// keys (processenv.DemandSpawnEnvKeys) are skipped the same way: the
// controller's own copy describes some other session's spawn.
func passthroughEnv() map[string]string {
	m := providerProcessPassthroughEnv()
	explicitKeys := supervisorServiceExplicitEnvKeys(os.Getenv("GC_SUPERVISOR_ENV"))
	explicit := make(map[string]bool, len(explicitKeys))
	for _, key := range explicitKeys {
		explicit[key] = true
	}
	for _, entry := range os.Environ() {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || val == "" || controllerOnlyEnvKeys[key] || processenv.IsDemandSpawnEnv(key) {
			continue
		}
		if !strings.HasPrefix(key, "GC_") && !explicit[key] {
			continue
		}
		m[key] = val
	}
	return m
}

// expandEnvMap returns a copy of m with $VAR references expanded against the
// controller's environment. This allows TOML-sourced env blocks to reference it,
// e.g. DOLTHUB_TOKEN = "$DOLTHUB_TOKEN". The controller-only keys read as empty
// here, so no config-authored value can copy one into a session under another
// name.
func expandEnvMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = processenv.ExpandSessionEnvValue(v)
	}
	return out
}

// mergeEnv combines multiple env maps into one. Later maps override earlier
// ones for the same key. Returns nil if all inputs are empty.
func mergeEnv(maps ...map[string]string) map[string]string {
	size := 0
	for _, m := range maps {
		size += len(m)
	}
	if size == 0 {
		return nil
	}
	out := make(map[string]string, size)
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// resolveRigForAgent returns the rig name for an agent based on its working
// directory. Returns empty string if the agent is not scoped to any rig.
// Paths are cleaned before comparison to handle trailing slashes and
// redundant separators.
func resolveRigForAgent(workDir string, rigs []config.Rig) string {
	cleanWork := filepath.Clean(workDir)
	for _, r := range rigs {
		if cleanWork == filepath.Clean(r.Path) {
			return r.Name
		}
	}
	return ""
}

// resolveOverlayDir resolves an overlay_dir path relative to cityPath.
// Returns the path unchanged if already absolute, or empty if not set.
func resolveOverlayDir(dir, cityPath string) string {
	if dir == "" || filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(cityPath, dir)
}

// imageChecker is implemented by session providers that support pre-checking
// container images (e.g., exec provider for Docker). Providers that don't
// support it simply don't implement this interface — checkAgentImages is a
// no-op for them.
type imageChecker interface {
	CheckImage(image string) error
}

// checkAgentImages verifies that all unique container images referenced by
// agents exist locally. Called once before the reconcile loop to fail fast
// instead of discovering a missing image after N serial start timeouts.
// Returns nil if the provider doesn't support image checking.
func checkAgentImages(sp runtime.Provider, agents []config.Agent, _ io.Writer) error {
	ic, ok := sp.(imageChecker)
	if !ok {
		return nil
	}
	seen := make(map[string]bool)
	for _, a := range agents {
		img := a.Env["GC_DOCKER_IMAGE"]
		if img == "" || seen[img] {
			continue
		}
		seen[img] = true
		if err := ic.CheckImage(img); err != nil {
			return fmt.Errorf("image pre-check: %w", err)
		}
	}
	return nil
}

// buildFingerprintExtra builds the fpExtra map for an agent's fingerprint
// from its config. Returns nil if no extra fields are present. Each key's
// runtime.FingerprintExtraChangePolicy decides whether a change drains:
// pool.min / pool.max are Ignore (allocation inputs, not session identity);
// wake_mode is NextStart (it decides how the next wake resumes); depends_on
// stays Restart.
//
// Note on pool.check omission: the default EffectiveScaleCheck string bakes
// the agent's QualifiedName into the shell expression. Different code paths
// in buildDesiredState resolve the same session bead with sometimes a base
// agent ("pool-name") and sometimes a deep-copied instance agent
// ("pool-name-1"), producing different pool.check strings and a different
// fingerprint for the same session bead on different ticks. The constant
// oscillation drives config-drift drain on every live pool/named session
// (minutes-into-work reaps — see gascity ga-00f). scale_check is a runtime
// probe for demand, not a behavioral-identity field; changes to ScaleCheck
// don't need to reap live sessions.
func buildFingerprintExtra(a *config.Agent) map[string]string {
	m := make(map[string]string)
	if a.MinActiveSessions != nil || a.MaxActiveSessions != nil || a.ScaleCheck != "" || a.DrainTimeout != "" {
		sp := scaleParamsFor(a)
		m["pool.min"] = strconv.Itoa(sp.Min)
		m["pool.max"] = strconv.Itoa(sp.Max)
	}
	if len(a.DependsOn) > 0 {
		m["depends_on"] = strings.Join(a.DependsOn, ",")
	}
	if a.WakeMode != "" && a.WakeMode != "resume" {
		m["wake_mode"] = a.WakeMode
	}
	if len(m) == 0 {
		return nil
	}
	return m
}
