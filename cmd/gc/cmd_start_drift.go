package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// driftFlags captures the operator-visible inputs that influence drift
// handling. DryRun and NoAutoRestart are the `--dry-run` and
// `--no-auto-restart` CLI flags; KillSwitchActive reflects the target
// city's `[daemon].auto_restart_on_drift = false` config kill switch.
//
// The remaining fields describe the other cities a restart of the shared
// machine-wide supervisor would cycle. OtherCities names every other
// registered city; TenantsUnknown means the registry could not be read, so
// the set of affected cities is unknown. OtherKillSwitches names the other
// cities whose own `[daemon].auto_restart_on_drift = false` kill switch
// forbids the restart; OtherUnreadable names, with the error, the other
// cities whose city.toml exists but cannot be read, so whether their kill
// switch forbids the restart is unknown. AllowSharedRestart is the
// `--allow-supervisor-restart` flag, which permits restarting a supervisor
// that serves other cities.
type driftFlags struct {
	DryRun             bool
	NoAutoRestart      bool
	KillSwitchActive   bool
	OtherCities        []string
	OtherKillSwitches  []string
	OtherUnreadable    []string
	TenantsUnknown     bool
	AllowSharedRestart bool
}

// driftRefusal names why drift handling refuses to restart the supervisor.
type driftRefusal int

const (
	// refusalNone means nothing blocks a restart.
	refusalNone driftRefusal = iota
	// refusalNoAutoRestart is the operator's `--no-auto-restart` flag.
	refusalNoAutoRestart
	// refusalKillSwitch is a `[daemon].auto_restart_on_drift = false`
	// kill switch in a city the restart would cycle.
	refusalKillSwitch
	// refusalKillSwitchUnknown means the city.toml of another city the
	// restart would cycle cannot be read, so whether its kill switch
	// forbids the restart is unknown.
	refusalKillSwitchUnknown
	// refusalTenantsUnknown means the city registry could not be read, so
	// the cities a restart would cycle are unknown.
	refusalTenantsUnknown
	// refusalSharedSupervisor means the supervisor also serves other
	// registered cities and the operator did not pass
	// --allow-supervisor-restart.
	refusalSharedSupervisor
)

// driftRestartRefusal returns the first reason in precedence order that
// blocks a supervisor restart for flags, or refusalNone.
func driftRestartRefusal(flags driftFlags) driftRefusal {
	switch {
	case flags.NoAutoRestart:
		return refusalNoAutoRestart
	case flags.KillSwitchActive || len(flags.OtherKillSwitches) > 0:
		return refusalKillSwitch
	case len(flags.OtherUnreadable) > 0:
		return refusalKillSwitchUnknown
	case flags.TenantsUnknown:
		return refusalTenantsUnknown
	case len(flags.OtherCities) > 0 && !flags.AllowSharedRestart:
		return refusalSharedSupervisor
	}
	return refusalNone
}

// driftCheckResult describes the action `gc start` should take for a
// given (drift state, flags) combination. Exactly one of the four
// disposition fields is set.
type driftCheckResult struct {
	// ProceedNormally means no drift; no action required.
	ProceedNormally bool

	// Restart means drift was detected and the operator authorized an
	// auto-restart. Caller must invoke restartSupervisor + PollReady.
	Restart bool

	// Error means drift was detected and a restart is refused (see
	// Refusal). Caller must print a remediation message and exit non-zero.
	Error bool

	// Refusal names why a restart is refused. It is set with Error, and
	// with DryRun when a real run would refuse.
	Refusal driftRefusal

	// DryRun means drift was detected but the operator passed
	// `--dry-run`. Caller prints "(would auto-restart; --dry-run)" and
	// exits 0 — the supervisor stays put.
	DryRun bool

	// BinaryDrift is true when the supervisor's reported buildID
	// differs from the local gc binary's. Surfaced separately so
	// callers can tailor the drift report.
	BinaryDrift bool

	// PackDrift lists the directories whose newest mtime is later
	// than the supervisor's recorded ParsedAt. Empty when no pack
	// roots drifted.
	PackDrift []string
}

// decideDriftAction is the pure decision function for `gc start`'s
// drift handling. It is called after a drift check has produced
// (binaryDrift, packDrift); given those plus the operator's flags, it
// returns the single action the caller should take.
//
// The function is intentionally pure: no I/O, no clocks, no globals.
// The twelve flag×outcome combinations from the designer brief
// (§ "Flag-combination matrix") and the other-city refusals are pinned by
// table tests, so behavioral changes here will surface as test diffs.
func decideDriftAction(local gcBinaryIdentity, sv SupervisorStatus, packDrift []string, flags driftFlags) driftCheckResult {
	binaryDrift := detectGCBinaryDrift(local, sv)
	hasDrift := binaryDrift || len(packDrift) > 0
	if !hasDrift {
		return driftCheckResult{ProceedNormally: true}
	}
	res := driftCheckResult{
		BinaryDrift: binaryDrift,
		PackDrift:   packDrift,
	}
	refusal := driftRestartRefusal(flags)
	switch {
	case flags.DryRun:
		// Dry-run wins over every other flag. The whole point is to
		// observe state without acting; Refusal reports what a real run
		// would do.
		res.DryRun = true
		res.Refusal = refusal
	case refusal != refusalNone:
		res.Error = true
		res.Refusal = refusal
	default:
		res.Restart = true
	}
	return res
}

// detectGCBinaryDrift reports whether the supervisor runs a different gc
// build than local. Build identities decide when both sides report one.
// Builds that carry no commit (homebrew-core sets only the version, so
// both sides report "unknown") fall back to comparing release versions, so
// an in-place `brew upgrade` is still detected. Callers only reach this for
// a supervisor that runs the same installation as local: a different
// installation is refused earlier (checkSupervisorBinaryBeforeRegister).
func detectGCBinaryDrift(local gcBinaryIdentity, sv SupervisorStatus) bool {
	if knownGCBuildID(local.BuildID) && knownGCBuildID(sv.BuildID) {
		return DetectBinaryDrift(local.BuildID, sv)
	}
	if knownGCVersion(local.Version) && knownGCVersion(sv.Version) {
		return normalizeGCVersion(local.Version) != normalizeGCVersion(sv.Version)
	}
	return DetectBinaryDrift(local.BuildID, sv)
}

// localGCBinaryIdentity is the invoking binary's build identity.
func localGCBinaryIdentity() gcBinaryIdentity {
	return gcBinaryIdentity{Version: version, BuildID: commit}
}

// supervisorIdentity is the data printSupervisorIdentity needs to
// render the always-print first line of `gc start` output.
type supervisorIdentity struct {
	PID     int
	ExePath string
	BuildID string
	Started time.Time
}

// printSupervisorIdentity writes the operator-facing first line of
// `gc start` output (FR-5 from the architect's brief). The format is
// pinned by tests:
//
//	Supervisor: pid=… exe=… buildID=… started=…
//
// `started=` is humanized (`2m ago`, `1h ago`, `just now`) per the
// designer brief's a11y guidance. An empty buildID surfaces as
// `buildID=(unknown)` so the operator sees why drift detection might
// be disabled.
func printSupervisorIdentity(w io.Writer, id supervisorIdentity, now time.Time) {
	buildToken := id.BuildID
	if buildToken == "" {
		buildToken = "(unknown)"
	}
	fmt.Fprintf(w, "Supervisor: pid=%d exe=%s buildID=%s started=%s\n", //nolint:errcheck // best-effort stderr
		id.PID, id.ExePath, buildToken, humanizeAge(now.Sub(id.Started)))
}

// humanizeAge formats a positive duration into the operator-friendly
// strings the designer brief requires. Negative durations (clocks
// jumped backward, or Started==zero) collapse to "just now".
func humanizeAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < 30*time.Second:
		return "just now"
	case d < time.Hour:
		minutes := int(d / time.Minute)
		if minutes < 1 {
			minutes = 1
		}
		return fmt.Sprintf("%dm ago", minutes)
	case d < 24*time.Hour:
		hours := int(d / time.Hour)
		return fmt.Sprintf("%dh ago", hours)
	default:
		days := int(d / (24 * time.Hour))
		return fmt.Sprintf("%dd ago", days)
	}
}

// driftReport collects what printDriftReport renders.
type driftReport struct {
	BinaryDrift       bool
	LocalBuildID      string
	SupervisorID      string
	LocalVersion      string
	SupervisorVersion string
	PackDrifted       []string
}

// printDriftReport writes the `Drift detected:` block. Wording is
// pinned by tests because both runbooks and log scrapers grep against
// these prefixes.
func printDriftReport(w io.Writer, r driftReport) {
	fmt.Fprintln(w, "Drift detected:") //nolint:errcheck // best-effort stderr
	if r.BinaryDrift {
		local := r.LocalBuildID
		if local == "" {
			local = "(unknown)"
		}
		sup := r.SupervisorID
		if sup == "" {
			sup = "(unknown)"
		}
		if !knownGCBuildID(r.LocalBuildID) || !knownGCBuildID(r.SupervisorID) {
			// Builds without a commit stamp drift by release version.
			if knownGCVersion(r.LocalVersion) && knownGCVersion(r.SupervisorVersion) {
				local, sup = "version "+r.LocalVersion, "version "+r.SupervisorVersion
			}
		}
		fmt.Fprintf(w, "  binary: local=%s supervisor=%s\n", local, sup) //nolint:errcheck // best-effort stderr
	}
	for _, dir := range r.PackDrifted {
		fmt.Fprintf(w, "  pack: %s\n", dir) //nolint:errcheck // best-effort stderr
	}
}

// driftReadyTimeout caps how long PollReady waits after a restart for
// the new supervisor to come up. Five seconds matches NFR-2 in the
// architect's brief. It also caps pollDelegatedRestartVerified's wait for
// a delegated restart to land its replacement.
var driftReadyTimeout = 5 * time.Second

// driftVerifyProbeTimeout bounds each supervisor Status probe inside
// pollDelegatedRestartVerified's post-restart verification poll.
var driftVerifyProbeTimeout = 2 * time.Second

// restartHelpersHook lets tests substitute a fake set of helpers for
// the production kill+spawn (or systemctl) side effects.
var restartHelpersHook = defaultRestartHelpers

// readSupervisorExePathHook lets tests avoid platform-specific process image lookups.
var readSupervisorExePathHook = readSupervisorExePath

// readProcExeLinkHook reads the raw /proc/<pid>/exe link target.
// Overridable for tests.
var readProcExeLinkHook = func(pid int) (string, error) {
	return os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
}

// driftRestartLoopMax / driftRestartLoopWindow define the loop-guard
// budget: at most 3 supervisor auto-restarts may occur within any
// 60-second window. Persistence is via driftRestartHistoryPath so the
// budget survives across `gc start` invocations — an in-memory guard
// would reset each cycle and never refuse a runaway loop.
const (
	driftRestartLoopMax    = 3
	driftRestartLoopWindow = 60 * time.Second
)

// startDriftProbe is what probeStartDrift learned about the live
// supervisor: its identity, its /health status, the restart guards that
// apply, and the resulting drift decision.
type startDriftProbe struct {
	PID        int
	ExePath    string
	ExeErr     error
	BaseURL    string
	Now        time.Time
	Identity   supervisorIdentity
	Status     SupervisorStatus
	Flags      driftFlags
	TenantsErr error
	Result     driftCheckResult
}

// probeStartDrift queries the live supervisor and decides what gc start
// would do about binary drift for cityPath, without printing or acting.
// It returns false when there is no supervisor to compare against or it
// cannot be reached; gc start then proceeds without a drift check.
func probeStartDrift(cityPath string) (startDriftProbe, bool) {
	pid := supervisorAliveHook()
	if pid == 0 {
		// No supervisor running. There's nothing to be stale relative
		// to; the registration step will spawn a fresh one.
		return startDriftProbe{}, false
	}

	exePath, exeErr := readSupervisorExePathHook(pid)
	baseURL, urlErr := supervisorAPIBaseURLHook()
	if urlErr != nil {
		// Without a base URL we can't query /health. Don't block
		// startup — just continue silently. (The operator's `gc start`
		// today doesn't do drift detection, so we prefer fail-open.)
		return startDriftProbe{}, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := newHTTPSupervisorClient(baseURL)
	status, statusErr := client.Status(ctx)
	if statusErr != nil {
		// Supervisor is alive (PID exists) but /health didn't respond.
		// Don't block startup; the registration step has its own retry.
		return startDriftProbe{}, false
	}

	now := time.Now()
	identity := supervisorIdentity{
		PID:     pid,
		ExePath: exePath,
		BuildID: status.BuildID,
		Started: now.Add(-time.Duration(status.UptimeSec) * time.Second),
	}
	if exeErr != nil {
		identity.ExePath = "(unreadable)"
	}

	flags := driftFlags{
		DryRun:             dryRunMode,
		NoAutoRestart:      noAutoRestartMode,
		KillSwitchActive:   !readDaemonAutoRestart(cityPath),
		AllowSharedRestart: allowSupervisorRestart,
	}
	var tenantsErr error
	if detectGCBinaryDrift(localGCBinaryIdentity(), status) {
		// Only a drifted supervisor can be restarted, so the other cities
		// it serves are read only once drift is known.
		var tenants supervisorTenants
		tenants, tenantsErr = driftRestartTenants(cityPath)
		flags.OtherCities, flags.OtherKillSwitches, flags.OtherUnreadable = tenants.Cities, tenants.KillSwitches, tenants.Unreadable
		flags.TenantsUnknown = tenantsErr != nil
	}
	return startDriftProbe{
		PID:        pid,
		ExePath:    exePath,
		ExeErr:     exeErr,
		BaseURL:    baseURL,
		Now:        now,
		Identity:   identity,
		Status:     status,
		Flags:      flags,
		TenantsErr: tenantsErr,
		Result:     decideDriftAction(localGCBinaryIdentity(), status, nil, flags),
	}, true
}

// printStartDriftRefusal writes the drift report and the reason gc start
// refuses to restart the supervisor.
func printStartDriftRefusal(w io.Writer, probe startDriftProbe) {
	printDriftReport(w, driftReport{
		BinaryDrift:       probe.Result.BinaryDrift,
		LocalBuildID:      commit,
		SupervisorID:      probe.Status.BuildID,
		LocalVersion:      version,
		SupervisorVersion: probe.Status.Version,
		PackDrifted:       probe.Result.PackDrift,
	})
	printDriftRefusal(w, probe.Result.Refusal, probe.Flags, probe.TenantsErr)
}

// runStartDriftCheck performs supervisor binary-drift detection and
// optionally auto-restarts the supervisor. It is called from
// `gc start` after the city path has been resolved but before the
// supervisor handshake — at that point we know:
//
//   - whether a supervisor is already running (supervisorAlive)
//   - the kill-switch state (city.toml [daemon].auto_restart_on_drift)
//   - the operator's flags (--no-auto-restart, --dry-run)
//
// Returns (exitCode, continue) where continue=false means the caller
// should `return exitCode` immediately. continue=true means no terminal
// drift action happened and the caller should proceed with normal start.
func runStartDriftCheck(cityPath string, stdout, stderr io.Writer) (int, bool) {
	probe, ok := probeStartDrift(cityPath)
	if !ok {
		return 0, true
	}
	printSupervisorIdentity(stdout, probe.Identity, probe.Now)
	pid, exePath, exeErr, baseURL, now := probe.PID, probe.ExePath, probe.ExeErr, probe.BaseURL, probe.Now
	status, flags, tenantsErr, res := probe.Status, probe.Flags, probe.TenantsErr, probe.Result

	switch {
	case res.ProceedNormally:
		return 0, true
	case res.DryRun:
		printDriftReport(stdout, driftReport{
			BinaryDrift:       res.BinaryDrift,
			LocalBuildID:      commit,
			SupervisorID:      status.BuildID,
			LocalVersion:      version,
			SupervisorVersion: status.Version,
			PackDrifted:       res.PackDrift,
		})
		printDriftDryRunOutcome(stdout, res.Refusal, flags, tenantsErr)
		return 0, false
	case res.Error:
		printStartDriftRefusal(stderr, probe)
		return 1, false
	case res.Restart:
		printDriftReport(stdout, driftReport{
			BinaryDrift:       res.BinaryDrift,
			LocalBuildID:      commit,
			SupervisorID:      status.BuildID,
			LocalVersion:      version,
			SupervisorVersion: status.Version,
			PackDrifted:       res.PackDrift,
		})
		delegation, delegated, derr := supervisorSystemdDelegation()
		if derr != nil {
			fmt.Fprintf(stderr, "error: cannot auto-restart supervisor: %v\n", derr) //nolint:errcheck // best-effort stderr
			return 1, false
		}
		serviceName := supervisorSystemdServiceName()
		systemdManaged := !delegated && supervisorSystemctlActive(serviceName)
		launchdLabel := supervisorLaunchdLabel()
		launchdManaged := !delegated && supervisorRuntimeGOOS == "darwin" && supervisorLaunchdActive(launchdLabel)
		if exeErr != nil && !delegated && !systemdManaged && !launchdManaged {
			// We can't safely auto-restart a supervisor whose
			// /proc/<pid>/exe we can't read — the kernel readlink is
			// the only reliable way to learn which binary to spawn,
			// and falling back to os.Executable() would launch the
			// caller's gc, not necessarily the supervisor's. The
			// usual cause is a uid mismatch between the operator
			// running gc start and the supervisor itself. Surface a
			// descriptive error rather than the silent
			// `(unreadable)` fallback so the operator can fix the
			// uid or opt out via --no-auto-restart.
			printUnreadableSupervisorRestartError(stderr, pid, exeErr)
			return 1, false
		}
		if !recordDriftRestartAttempt(driftRestartHistoryPath(), driftRestartLoopMax, driftRestartLoopWindow, now) {
			fmt.Fprintln(stderr, "error: supervisor restart loop detected (3 restarts in 60s); refusing further restarts. Investigate the stale state with 'gc trace' and consider 'gc stop --force'.") //nolint:errcheck // best-effort stderr
			return 1, false
		}
		spec := restartSpec{
			SystemdManaged: systemdManaged,
			LaunchdManaged: launchdManaged,
			PID:            pid,
			ExePath:        exePath,
			Argv:           []string{"supervisor", "run"},
			ServiceName:    serviceName,
			LaunchdLabel:   launchdLabel,
		}
		mode := "direct"
		switch {
		case delegated:
			mode = "systemd-delegated"
		case systemdManaged:
			mode = "systemd-managed"
		case launchdManaged:
			mode = "launchd-managed"
		}
		fmt.Fprintf(stdout, "Restarting supervisor (%s)...", mode) //nolint:errcheck // best-effort stdout
		t0 := time.Now()
		var restartErr error
		if delegated {
			// try-restart: restart only if the unit is running. The drift
			// path only fires when a supervisor is alive, and a stopped
			// delegated unit must stay stopped — its operator owns starts.
			restartErr = runDelegatedSystemctlTimeout(delegation, "try-restart", delegatedSystemctlJobTimeout)
		} else {
			restartErr = restartSupervisor(spec, restartHelpersHook())
		}
		// A bounded delegated try-restart timeout is not terminal: the
		// restart job can still complete inside systemd after the CLI stops
		// waiting, so fall through to PollReady and the post-restart drift
		// verification below, which confirm whether the supervisor was
		// actually replaced. Ordinary restart failures stay terminal.
		if restartErr != nil && !isDelegatedSystemctlTimeout(restartErr) {
			fmt.Fprintln(stdout)                                                      //nolint:errcheck // best-effort stdout
			fmt.Fprintf(stderr, "error: supervisor restart failed: %v\n", restartErr) //nolint:errcheck // best-effort stderr
			return 1, false
		}
		if delegated {
			// A delegated try-restart can fall through a bounded CLI timeout
			// (or restart the unit asynchronously) with systemd's restart job
			// still in flight, so the OLD supervisor may keep answering
			// /health for a moment. A single early probe — or PollReady, which
			// answers from whatever serves /health — would then misreport "was
			// not replaced" before the late replacement lands. Poll for genuine
			// replacement *and* drift-clearance evidence until it is observed
			// or driftReadyTimeout expires, then surface the last obstacle.
			if msg := pollDelegatedRestartVerified(baseURL, pid, status.BuildID, commit, delegation, driftReadyTimeout); msg != "" {
				fmt.Fprintln(stdout)             //nolint:errcheck // best-effort stdout
				fmt.Fprintf(stderr, "%s\n", msg) //nolint:errcheck // best-effort stderr
				return 1, false
			}
		} else {
			// Wait for the new supervisor to come up.
			if err := PollReady(newHTTPSupervisorClient(baseURL), driftReadyTimeout); err != nil {
				fmt.Fprintln(stdout)                                                                                                                                                  //nolint:errcheck // best-effort stdout
				fmt.Fprintf(stderr, "error: supervisor restart timed out after %s; check '%s' for details. Last known pid=%d.\n", driftReadyTimeout, supervisorStatusGuidance(), pid) //nolint:errcheck // best-effort stderr
				return 1, false
			}
		}
		fmt.Fprintf(stdout, " ready (%s).\n", humanizeReadyDuration(time.Since(t0))) //nolint:errcheck // best-effort stdout

		// Re-print the Supervisor: line so the operator's last memory
		// is of the post-restart state, not the drift report.
		newPID, newStatus, identityErr := awaitRestartedSupervisorIdentity(baseURL, driftReadyTimeout)
		if newPID != 0 {
			// Record the just-restarted PID so the downstream
			// registerCityWithSupervisorNamed → ensureNoStandaloneController
			// check doesn't misclassify our own new supervisor as a
			// competing standalone during the brief window before the
			// registry catches up.
			justRestartedSupervisorPID = newPID
		}
		if identityErr != nil {
			fmt.Fprintf(stderr, "gc start: warning: restarted supervisor not confirmed within %s: %v; skipping the post-restart Supervisor: line\n", driftReadyTimeout, identityErr) //nolint:errcheck // best-effort stderr
		} else {
			newExe, _ := readSupervisorExePathHook(newPID)
			printSupervisorIdentity(stdout, supervisorIdentity{
				PID:     newPID,
				ExePath: newExe,
				BuildID: newStatus.BuildID,
				Started: time.Now().Add(-time.Duration(newStatus.UptimeSec) * time.Second),
			}, time.Now())
		}
		// Successful auto-restart is non-terminal: the caller continues
		// into normal supervisor registration / start so the requested
		// city actually comes up. Returning false here would leave the
		// restarted supervisor running but the city un-registered.
		return 0, true
	}
	// Unreachable; decideDriftAction always sets exactly one disposition.
	return 0, true
}

// supervisorTenants describes the registered cities, other than the
// target, that a restart of the shared supervisor would cycle.
type supervisorTenants struct {
	// Cities labels every other registered city as "name (path)".
	Cities []string
	// KillSwitches labels the cities whose
	// [daemon].auto_restart_on_drift = false kill switch forbids the
	// restart.
	KillSwitches []string
	// Unreadable labels, as "name (path): error", the cities whose
	// city.toml exists but cannot be read, so whether their kill switch
	// forbids the restart is unknown.
	Unreadable []string
}

// driftRestartTenants reads the registered cities other than cityPath that
// a restart of the shared supervisor would cycle, and each one's kill
// switch. The error is the registry read error.
func driftRestartTenants(cityPath string) (supervisorTenants, error) {
	others, err := otherRegisteredCities(cityPath)
	if err != nil {
		return supervisorTenants{}, fmt.Errorf("reading the city registry: %w", err)
	}
	tenants := supervisorTenants{Cities: make([]string, 0, len(others))}
	for _, e := range others {
		label := fmt.Sprintf("%s (%s)", e.EffectiveName(), e.Path)
		tenants.Cities = append(tenants.Cities, label)
		killSwitch, err := readCityKillSwitch(e.Path)
		switch {
		case err != nil:
			tenants.Unreadable = append(tenants.Unreadable, fmt.Sprintf("%s: %v", label, err))
		case killSwitch:
			tenants.KillSwitches = append(tenants.KillSwitches, label)
		}
	}
	return tenants, nil
}

// printCityList writes each of cities on its own indented line after
// prefix.
func printCityList(w io.Writer, prefix string, cities []string) {
	for _, city := range cities {
		fmt.Fprintf(w, "  %s%s\n", prefix, city) //nolint:errcheck // best-effort output
	}
}

// printDriftRefusal writes the operator-facing error for a drift restart
// refused for refusal. tenantsErr is the registry read error behind
// refusalTenantsUnknown.
func printDriftRefusal(w io.Writer, refusal driftRefusal, flags driftFlags, tenantsErr error) {
	guidance := supervisorRestartGuidance()
	switch refusal {
	case refusalKillSwitch:
		if flags.KillSwitchActive {
			fmt.Fprintf(w, "error: supervisor binary drift; auto-restart disabled by [daemon].auto_restart_on_drift in city.toml. Restart manually with '%s'.\n", guidance) //nolint:errcheck // best-effort stderr
		}
		if len(flags.OtherKillSwitches) > 0 {
			fmt.Fprintln(w, "error: supervisor binary drift; auto-restart disabled by [daemon].auto_restart_on_drift = false in the city.toml of other cities the shared supervisor serves:") //nolint:errcheck // best-effort stderr
			printCityList(w, "- ", flags.OtherKillSwitches)
			fmt.Fprintf(w, "Restart manually with '%s'.\n", guidance) //nolint:errcheck // best-effort stderr
		}
	case refusalKillSwitchUnknown:
		fmt.Fprintln(w, "error: supervisor binary drift; cannot read the city.toml of other cities the shared supervisor serves, so whether their [daemon].auto_restart_on_drift kill switch forbids a restart is unknown:") //nolint:errcheck // best-effort stderr
		printCityList(w, "- ", flags.OtherUnreadable)
		fmt.Fprintf(w, "Fix those files, or restart the supervisor explicitly with '%s'.\n", guidance) //nolint:errcheck // best-effort stderr
	case refusalTenantsUnknown:
		fmt.Fprintf(w, "error: supervisor binary drift; cannot tell which other cities the shared supervisor serves (%v), so it will not be restarted from a city-scoped command. Restart it explicitly with '%s'.\n", tenantsErr, guidance) //nolint:errcheck // best-effort stderr
	case refusalSharedSupervisor:
		fmt.Fprintf(w, "error: supervisor binary drift; the shared supervisor also serves %s:\n", pluralCities(len(flags.OtherCities))) //nolint:errcheck // best-effort stderr
		printCityList(w, "- ", flags.OtherCities)
		fmt.Fprintf(w, "Restarting it would cycle every city above, so a city-scoped command will not do it. Restart it explicitly with '%s', or rerun with --%s.\n", guidance, allowSupervisorRestartFlag) //nolint:errcheck // best-effort stderr
	default:
		fmt.Fprintf(w, "error: supervisor binary drift; rerun 'gc start' (or '%s') to apply changes.\n", guidance) //nolint:errcheck // best-effort stderr
	}
}

// printDriftDryRunOutcome writes what a real `gc start` would do about the
// drift: auto-restart, or refuse for refusal, and which other cities a
// restart would cycle.
func printDriftDryRunOutcome(w io.Writer, refusal driftRefusal, flags driftFlags, tenantsErr error) {
	switch refusal {
	case refusalNone:
		fmt.Fprintln(w, "(would auto-restart; --dry-run)") //nolint:errcheck // best-effort stdout
	case refusalNoAutoRestart:
		fmt.Fprintln(w, "(would refuse to auto-restart: --no-auto-restart; --dry-run)") //nolint:errcheck // best-effort stdout
	case refusalKillSwitch:
		fmt.Fprintln(w, "(would refuse to auto-restart: [daemon].auto_restart_on_drift = false; --dry-run)") //nolint:errcheck // best-effort stdout
		printCityList(w, "kill switch set by: ", flags.OtherKillSwitches)
	case refusalKillSwitchUnknown:
		fmt.Fprintln(w, "(would refuse to auto-restart: cannot read the [daemon].auto_restart_on_drift kill switch of other cities; --dry-run)") //nolint:errcheck // best-effort stdout
		printCityList(w, "unreadable city.toml: ", flags.OtherUnreadable)
	case refusalTenantsUnknown:
		fmt.Fprintf(w, "(would refuse to auto-restart: cannot tell which other cities the shared supervisor serves (%v); --dry-run)\n", tenantsErr) //nolint:errcheck // best-effort stdout
	case refusalSharedSupervisor:
		fmt.Fprintf(w, "(would refuse to auto-restart: the shared supervisor also serves other cities; pass --%s to allow it; --dry-run)\n", allowSupervisorRestartFlag) //nolint:errcheck // best-effort stdout
	}
	if len(flags.OtherCities) > 0 {
		fmt.Fprintf(w, "A supervisor restart would cycle %s:\n", pluralCities(len(flags.OtherCities))) //nolint:errcheck // best-effort stdout
		printCityList(w, "- ", flags.OtherCities)
	}
}

// pluralCities renders "1 other registered city" / "N other registered cities".
func pluralCities(n int) string {
	if n == 1 {
		return "1 other registered city"
	}
	return fmt.Sprintf("%d other registered cities", n)
}

// pollDelegatedRestartVerified polls the supervisor API after a delegated
// `systemctl try-restart` until it observes that the supervisor was both
// replaced (a new PID, or a new served build identity) and is no longer
// drifted (the served build matches localBuildID), or readyTimeout
// expires. It returns "" on success; otherwise it returns the
// operator-facing diagnostic for the last obstacle observed.
//
// Polling — rather than a single probe — is load-bearing for the
// bounded-timeout fall-through: a `systemctl try-restart` that exceeds
// delegatedSystemctlJobTimeout leaves systemd's restart job running while
// the OLD supervisor still answers /health, so verifying once would
// misreport "was not replaced" before the late replacement lands. The
// failure arms it can report — an unverifiable probe, a supervisor that was
// never replaced, and a replacement whose ExecStart still serves the
// drifted build — mirror the single-probe checks they replace.
func pollDelegatedRestartVerified(baseURL string, oldPID int, oldBuildID, localBuildID string, d systemdDelegation, readyTimeout time.Duration) string {
	client := newHTTPSupervisorClient(baseURL)
	deadline := time.Now().Add(readyTimeout)
	var lastMsg string
	for {
		vctx, vcancel := context.WithTimeout(context.Background(), driftVerifyProbeTimeout)
		verifyStatus, verifyErr := client.Status(vctx)
		vcancel()
		switch {
		case verifyErr != nil:
			lastMsg = fmt.Sprintf("error: cannot verify supervisor after '%s': %v; check '%s'", d.commandHint("try-restart"), verifyErr, supervisorStatusGuidance())
		default:
			verifyPID := supervisorAliveHook()
			switch {
			case verifyPID == oldPID && verifyStatus.BuildID == oldBuildID:
				lastMsg = fmt.Sprintf("error: supervisor was not replaced by '%s': PID %d still serving build %s; it is not managed by delegated unit %s — stop it with 'gc supervisor stop' (%s unset), or fix the delegation env", d.commandHint("try-restart"), verifyPID, verifyStatus.BuildID, d.Unit, supervisorSystemdUnitEnv)
			case detectGCBinaryDrift(gcBinaryIdentity{BuildID: localBuildID, Version: version}, verifyStatus):
				lastMsg = fmt.Sprintf("error: supervisor restarted by '%s' but still serves drifted build %s (local build %s); unit %s's ExecStart does not launch the updated gc binary — point the unit at the new binary, or fix the delegation env", d.commandHint("try-restart"), verifyStatus.BuildID, localBuildID, d.Unit)
			default:
				// Replaced and drift cleared.
				return ""
			}
		}
		if !time.Now().Before(deadline) {
			return lastMsg
		}
		time.Sleep(supervisorReadyPollInterval)
	}
}

// awaitRestartedSupervisorIdentity waits up to timeout for a just-restarted
// supervisor to answer on its control socket and serve a decodable /health,
// and returns its PID and status for the post-restart Supervisor: line.
//
// PollReady's 2xx is not enough: runSupervisor starts serving /health before
// it binds its control socket, so the first socket probe after that 2xx can
// find nothing listening yet (ga-ai1gn9p5). The returned PID is non-zero
// whenever the socket answered, even when /health could not then be read
// within timeout; the error names the last obstacle.
func awaitRestartedSupervisorIdentity(baseURL string, timeout time.Duration) (int, SupervisorStatus, error) {
	client := newHTTPSupervisorClient(baseURL)
	deadline := time.Now().Add(timeout)
	pid := 0
	for {
		var lastErr error
		if pid == 0 {
			pid = supervisorAliveHook()
		}
		if pid == 0 {
			lastErr = errors.New("its control socket did not answer")
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), driftVerifyProbeTimeout)
			status, err := client.Status(ctx)
			cancel()
			if err == nil {
				return pid, status, nil
			}
			lastErr = fmt.Errorf("reading its /health: %w", err)
		}
		if !time.Now().Before(deadline) {
			return pid, SupervisorStatus{}, lastErr
		}
		time.Sleep(supervisorReadyPollInterval)
	}
}

// readSupervisorExeLink resolves the supervisor's executable through
// readProcExeLinkHook and reports whether the kernel marked the link target
// " (deleted)": the file the process was started from has since been
// unlinked or replaced.
func readSupervisorExeLink(pid int) (string, bool, error) {
	target, err := readProcExeLinkHook(pid)
	if err != nil {
		return "", false, err
	}
	path, deleted := strings.CutSuffix(target, " (deleted)")
	return path, deleted, nil
}

// readDaemonAutoRestart reads the target city's
// [daemon].auto_restart_on_drift setting. Returns true (the safe default)
// when city.toml can't be read or decoded — startup-blocking config errors
// are a separate concern and shouldn't piggy-back on the drift path.
func readDaemonAutoRestart(cityPath string) bool {
	killSwitch, err := readCityKillSwitch(cityPath)
	return err != nil || !killSwitch
}

// readCityKillSwitch reports whether the city.toml in cityPath sets the
// [daemon].auto_restart_on_drift = false kill switch. It decodes only that
// key, matching it as the config loader does, so an error elsewhere in the
// file cannot hide the kill switch. A missing city.toml (a registry entry
// whose city is gone) sets none; one that exists but cannot be read or
// decoded returns the error.
func readCityKillSwitch(cityPath string) (bool, error) {
	tomlPath := filepath.Join(cityPath, "city.toml")
	data, err := os.ReadFile(tomlPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var peek struct {
		Daemon struct {
			AutoRestartOnDrift *bool `toml:"auto_restart_on_drift"`
		} `toml:"daemon"`
	}
	if _, err := toml.Decode(string(data), &peek); err != nil {
		return false, fmt.Errorf("parsing %s: %w", tomlPath, err)
	}
	daemon := config.DaemonConfig{AutoRestartOnDrift: peek.Daemon.AutoRestartOnDrift}
	return !daemon.AutoRestartOnDriftEnabled(), nil
}

// defaultRestartHelpers wires the production restartHelpers using the
// existing mockable supervisorSystemctlRun hook for systemd, and
// syscall.Kill / a backgrounded exec.Cmd for direct launches.
func defaultRestartHelpers() restartHelpers {
	return restartHelpers{
		Systemctl: supervisorSystemctlRun,
		Launchctl: supervisorLaunchctlRun,
		Kill:      platformDriftRestartKill,
		WaitExit: func(pid int) error {
			return waitForPIDExit(pid, driftKillTimeout, driftKillEscalateTimeout)
		},
		Spawn:           spawnDetachedSupervisor,
		KeepTmuxSockets: refuseSupervisorRestartTmuxSocketDirMove,
	}
}

// driftKillTimeout caps how long the direct-restart path waits for the
// SIGTERM'd supervisor to actually exit before escalating to SIGKILL.
// Five seconds matches the supervisor's own graceful-shutdown budget.
//
// driftKillEscalateTimeout caps the post-SIGKILL wait. The kernel
// reaps almost immediately; one second is a generous upper bound.
var (
	driftKillTimeout         = 5 * time.Second
	driftKillEscalateTimeout = 1 * time.Second
)

// waitForPIDExit blocks until the process at pid is gone, escalating
// to SIGKILL if SIGTERM did not take effect within timeout. Returns
// nil once the shared PID probe reports no live process.
//
// PID-recycling races are not addressed here — the window between
// SIGTERM and SIGKILL is short enough (seconds) that a recycled PID
// reaching the same value is vanishingly unlikely under normal load.
func waitForPIDExit(pid int, timeout, escalate time.Duration) error {
	if pidGone(pid) {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		if pidGone(pid) {
			return nil
		}
	}
	// Escalate to SIGKILL. We deliberately ignore the SIGKILL error —
	// the only failure mode here is that the process already exited
	// between our last probe and the signal call, which is not a real
	// error from the caller's perspective.
	_ = platformKill(pid, syscall.SIGKILL)
	deadline = time.Now().Add(escalate)
	for time.Now().Before(deadline) {
		if pidGone(pid) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("pid %d still alive after SIGKILL", pid)
}

func pidGone(pid int) bool {
	return !pidutil.Alive(pid)
}

// humanizeReadyDuration formats a sub-minute duration as `0.7s`-style
// for the `Restarting... ready (X)` line.
func humanizeReadyDuration(d time.Duration) string {
	secs := d.Seconds()
	return fmt.Sprintf("%.1fs", secs)
}

// spawnDetachedSupervisor starts a backgrounded supervisor process,
// inheriting the operator's environment minus any agent-session identity, and
// writing logs to the same path doSupervisorStart uses. The child is fully
// detached so the `gc start` invocation can return without orphaning it.
func spawnDetachedSupervisor(exe string, argv ...string) error {
	logPath := supervisorLogPath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("creating log dir: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening log: %w", err)
	}
	defer logFile.Close() //nolint:errcheck // best-effort cleanup
	child := exec.Command(exe, argv...)
	child.SysProcAttr = backgroundSysProcAttr()
	child.Stdin = nil
	child.Stdout = logFile
	child.Stderr = logFile
	// The supervisor is Setpgid and outlives this `gc start`, so it reparents
	// to init; inheriting an agent shell's session identity would make it that
	// session's orphan-sweep target once the session closes (#6316).
	child.Env = driftRestartSupervisorEnv(os.Environ())
	disableProductMetricsForChild(child)
	return child.Start()
}
