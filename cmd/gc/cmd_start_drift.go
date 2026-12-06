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

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// driftFlags captures the operator-visible inputs that influence drift
// handling. DryRun and NoAutoRestart are the `--dry-run` and
// `--no-auto-restart` CLI flags; KillSwitchActive reflects the
// `[daemon].auto_restart_on_drift = false` config kill switch.
//
// The remaining fields describe the other registered cities that ride the
// shared machine-wide supervisor (#6798): OtherCities lists their names,
// OtherKillSwitches the subset whose own kill switch is active,
// TenantsUnknown marks a registry that could not be read (the restart
// decision then fails closed), and AllowSharedRestart is the
// `--allow-supervisor-restart` flag authorizing a restart that would cycle
// them anyway.
type driftFlags struct {
	DryRun             bool
	NoAutoRestart      bool
	KillSwitchActive   bool
	OtherCities        []string
	OtherKillSwitches  []string
	TenantsUnknown     bool
	AllowSharedRestart bool
}

// driftRefusal names why a drift check refused to auto-restart, so callers
// print the right remediation without re-deriving the decision.
type driftRefusal int

const (
	refusalNone driftRefusal = iota
	// refusalNoAutoRestart: the operator passed --no-auto-restart.
	refusalNoAutoRestart
	// refusalKillSwitch: the target city's or another registered city's
	// [daemon].auto_restart_on_drift = false blocked the restart.
	refusalKillSwitch
	// refusalTenantsUnknown: the city registry could not be read, so the
	// restart cannot know which cities it would cycle.
	refusalTenantsUnknown
	// refusalSharedSupervisor: other registered cities ride the shared
	// supervisor and the operator did not pass --allow-supervisor-restart.
	refusalSharedSupervisor
)

// driftCheckResult describes the action `gc start` should take for a
// given (drift state, flags) combination. Exactly one of the four
// disposition fields is set.
type driftCheckResult struct {
	// ProceedNormally means no drift; no action required.
	ProceedNormally bool

	// Restart means drift was detected and the operator authorized an
	// auto-restart. Caller must invoke restartSupervisor + PollReady.
	Restart bool

	// Error means drift was detected and the operator opted out of
	// auto-restart (or the kill switch was active). Caller must print
	// a remediation message and exit non-zero.
	Error bool

	// DryRun means drift was detected but the operator passed
	// `--dry-run`. Caller prints what a real run would do — "(would
	// auto-restart; --dry-run)" or a would-refuse summary naming the
	// cities a restart would cycle — and exits 0. The supervisor stays
	// put.
	DryRun bool

	// Refusal is set exactly when Error is true; it names the refusal
	// kind so the caller prints the right remediation message.
	Refusal driftRefusal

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
// The flag×outcome combinations from the designer brief
// (§ "Flag-combination matrix") — including the shared-supervisor cells —
// are pinned by table tests, so behavioral changes here will surface as
// test diffs.
//
// Precedence on drift: --dry-run wins; then --no-auto-restart; then any
// city's [daemon].auto_restart_on_drift kill switch (config beats flags);
// then an unreadable registry; then other registered cities without
// --allow-supervisor-restart. Only then may the shared supervisor restart.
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
	switch {
	case flags.DryRun:
		// Dry-run wins over every other flag. The whole point is to
		// observe state without acting.
		res.DryRun = true
	case flags.NoAutoRestart:
		res.Error = true
		res.Refusal = refusalNoAutoRestart
	case flags.KillSwitchActive || len(flags.OtherKillSwitches) > 0:
		res.Error = true
		res.Refusal = refusalKillSwitch
	case flags.TenantsUnknown:
		res.Error = true
		res.Refusal = refusalTenantsUnknown
	case len(flags.OtherCities) > 0 && !flags.AllowSharedRestart:
		res.Error = true
		res.Refusal = refusalSharedSupervisor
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

// startDriftState is the probed drift state of the live supervisor plus
// the decision about what to do with it. It carries everything the acting
// callers (runStartDriftCheck, restartDriftPreflight) need so the probe
// itself stays free of supervisor-state side effects.
type startDriftState struct {
	pid     int
	exePath string
	exeErr  error
	baseURL string
	status  SupervisorStatus
	flags   driftFlags
	res     driftCheckResult
	// tenantsErr is the registry read error behind flags.TenantsUnknown,
	// surfaced in the refusal message.
	tenantsErr error
}

// probeStartDrift probes the live supervisor and decides the drift action
// without performing it: no restart, no loop-guard write, no registration.
// It prints only the Supervisor: identity line. ok=false covers the
// fail-open arms (no supervisor, no base URL, unreachable /health): the
// caller proceeds with the start and the registration step handles liveness.
//
// City inputs (the target's kill switch, the other registered cities, and
// their kill switches) are gathered only after drift has been detected, so
// the common no-drift start does no registry or city.toml reads. A registry
// read error fails closed: TenantsUnknown marks it and the decision refuses
// rather than guessing at the blast radius.
func probeStartDrift(cityPath string, stdout io.Writer) (startDriftState, bool) {
	pid := supervisorAliveHook()
	if pid == 0 {
		// No supervisor running. There's nothing to be stale relative
		// to; the registration step will spawn a fresh one.
		return startDriftState{}, false
	}

	exePath, exeErr := readSupervisorExePathHook(pid)
	baseURL, urlErr := supervisorAPIBaseURLHook()
	if urlErr != nil {
		// Without a base URL we can't query /health. Don't block
		// startup — just continue silently. (The operator's `gc start`
		// today doesn't do drift detection, so we prefer fail-open.)
		return startDriftState{}, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := newHTTPSupervisorClient(baseURL)
	status, statusErr := client.Status(ctx)
	if statusErr != nil {
		// Supervisor is alive (PID exists) but /health didn't respond.
		// Don't block startup; the registration step has its own retry.
		return startDriftState{}, false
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
	printSupervisorIdentity(stdout, identity, now)

	st := startDriftState{
		pid:     pid,
		exePath: exePath,
		exeErr:  exeErr,
		baseURL: baseURL,
		status:  status,
		flags: driftFlags{
			DryRun:             dryRunMode,
			NoAutoRestart:      noAutoRestartMode,
			AllowSharedRestart: allowSupervisorRestartMode,
		},
	}
	if !detectGCBinaryDrift(localGCBinaryIdentity(), status) {
		st.res = driftCheckResult{ProceedNormally: true}
		return st, true
	}
	st.flags.KillSwitchActive = !readDaemonAutoRestart(cityPath)
	others, err := otherRegisteredCities(cityPath)
	if err != nil {
		st.flags.TenantsUnknown = true
		st.tenantsErr = err
	} else {
		for _, e := range others {
			st.flags.OtherCities = append(st.flags.OtherCities, e.EffectiveName())
			if !readDaemonAutoRestart(e.Path) {
				st.flags.OtherKillSwitches = append(st.flags.OtherKillSwitches, e.EffectiveName())
			}
		}
	}
	st.res = decideDriftAction(localGCBinaryIdentity(), status, nil, st.flags)
	return st, true
}

// runStartDriftCheck performs supervisor binary-drift detection and
// optionally auto-restarts the supervisor. It is called from
// `gc start` after the city path has been resolved but before the
// supervisor handshake — at that point we know:
//
//   - whether a supervisor is already running (supervisorAlive)
//   - the kill-switch state (city.toml [daemon].auto_restart_on_drift)
//   - the operator's flags (--no-auto-restart, --dry-run,
//     --allow-supervisor-restart)
//
// Returns (exitCode, continue) where continue=false means the caller
// should `return exitCode` immediately. continue=true means no terminal
// drift action happened and the caller should proceed with normal start.
func runStartDriftCheck(cityPath string, stdout, stderr io.Writer) (int, bool) {
	st, ok := probeStartDrift(cityPath, stdout)
	if !ok || st.res.ProceedNormally {
		return 0, true
	}

	switch {
	case st.res.DryRun:
		printDriftReport(stdout, driftReport{
			BinaryDrift:       st.res.BinaryDrift,
			LocalBuildID:      commit,
			SupervisorID:      st.status.BuildID,
			LocalVersion:      version,
			SupervisorVersion: st.status.Version,
			PackDrifted:       st.res.PackDrift,
		})
		fmt.Fprintf(stdout, "(%s; --dry-run)\n", dryRunPreviewLine(st)) //nolint:errcheck // best-effort stdout
		return 0, false
	case st.res.Error:
		printDriftReport(stderr, st.driftReport())
		st.printDriftRefusal(stderr)
		return 1, false
	case st.res.Restart:
		return runStartDriftRestart(st, stdout, stderr)
	}
	// Unreachable; decideDriftAction always sets exactly one disposition.
	return 0, true
}

// dryRunPreviewLine reports what runStartDriftCheck would do without
// --dry-run, so the dry-run report previews the real run: "would
// auto-restart", or the summary of the refusal a real run would print —
// naming the cities a supervisor restart would cycle. It recomputes the
// decision with DryRun cleared and prints nothing.
func dryRunPreviewLine(st startDriftState) string {
	liveFlags := st.flags
	liveFlags.DryRun = false
	live := decideDriftAction(localGCBinaryIdentity(), st.status, st.res.PackDrift, liveFlags)
	if !live.Error {
		return "would auto-restart"
	}
	switch live.Refusal {
	case refusalNoAutoRestart:
		return "would refuse: --no-auto-restart is set"
	case refusalKillSwitch:
		if len(liveFlags.OtherKillSwitches) > 0 {
			return fmt.Sprintf("would refuse: auto-restart disabled by [daemon].auto_restart_on_drift = false in city.toml for %s", quotedNameList(liveFlags.OtherKillSwitches))
		}
		return "would refuse: auto-restart disabled by [daemon].auto_restart_on_drift in city.toml"
	case refusalTenantsUnknown:
		return fmt.Sprintf("would refuse: the supervisor city registry cannot be read (%v)", st.tenantsErr)
	default: // refusalSharedSupervisor
		noun := "city"
		if len(liveFlags.OtherCities) != 1 {
			noun = "cities"
		}
		return fmt.Sprintf("would refuse: restarting the supervisor would cycle %d other registered %s (%s)", len(liveFlags.OtherCities), noun, quotedNameList(liveFlags.OtherCities))
	}
}

// driftReport renders the drift-report payload for a probed state.
func (st startDriftState) driftReport() driftReport {
	return driftReport{
		BinaryDrift:       st.res.BinaryDrift,
		LocalBuildID:      commit,
		SupervisorID:      st.status.BuildID,
		LocalVersion:      version,
		SupervisorVersion: st.status.Version,
		PackDrifted:       st.res.PackDrift,
	}
}

// printDriftRefusal prints the remediation message for a refused drift
// restart. The refusal kind picks the wording; every arm names the manual
// supervisor restart command, and the shared-supervisor arms name the flag
// that would authorize the restart.
func (st startDriftState) printDriftRefusal(w io.Writer) {
	switch st.res.Refusal {
	case refusalNoAutoRestart:
		fmt.Fprintf(w, "error: supervisor binary drift; rerun 'gc start' (or '%s') to apply changes.\n", supervisorRestartGuidance()) //nolint:errcheck // best-effort stderr
	case refusalKillSwitch:
		if len(st.flags.OtherKillSwitches) > 0 {
			fmt.Fprintf(w, "error: supervisor binary drift; auto-restart disabled by [daemon].auto_restart_on_drift = false in city.toml for %s. Restart manually with '%s'.\n", quotedNameList(st.flags.OtherKillSwitches), supervisorRestartGuidance()) //nolint:errcheck // best-effort stderr
		} else {
			fmt.Fprintf(w, "error: supervisor binary drift; auto-restart disabled by [daemon].auto_restart_on_drift in city.toml. Restart manually with '%s'.\n", supervisorRestartGuidance()) //nolint:errcheck // best-effort stderr
		}
	case refusalTenantsUnknown:
		fmt.Fprintf(w, "error: supervisor binary drift; the supervisor city registry cannot be read (%v), so gc will not restart the shared supervisor without knowing which cities it serves. Rerun with --allow-supervisor-restart, or restart manually with '%s'.\n", st.tenantsErr, supervisorRestartGuidance()) //nolint:errcheck // best-effort stderr
	case refusalSharedSupervisor:
		noun := "city"
		if len(st.flags.OtherCities) != 1 {
			noun = "cities"
		}
		fmt.Fprintf(w, "error: supervisor binary drift; restarting the supervisor would cycle %d other registered %s (%s). Rerun with --allow-supervisor-restart to restart it anyway, or restart it deliberately with '%s'.\n", len(st.flags.OtherCities), noun, quotedNameList(st.flags.OtherCities), supervisorRestartGuidance()) //nolint:errcheck // best-effort stderr
	}
}

// quotedNameList renders city names as a comma-separated quoted list for
// operator-facing refusal and notice messages.
func quotedNameList(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "'" + n + "'"
	}
	return strings.Join(quoted, ", ")
}

// runStartDriftRestart executes the authorized drift restart: the loop
// guard, all four restart modes, readiness verification, and the
// post-restart Supervisor: identity line. It returns (exitCode, continue);
// a successful restart is non-terminal so the caller proceeds into city
// registration.
func runStartDriftRestart(st startDriftState, stdout, stderr io.Writer) (int, bool) {
	printDriftReport(stdout, st.driftReport())
	delegation, delegated, derr := supervisorSystemdDelegation()
	if derr != nil {
		fmt.Fprintf(stderr, "error: cannot auto-restart supervisor: %v\n", derr) //nolint:errcheck // best-effort stderr
		return 1, false
	}
	serviceName := supervisorSystemdServiceName()
	systemdManaged := !delegated && supervisorSystemctlActive(serviceName)
	launchdLabel := supervisorLaunchdLabel()
	launchdManaged := !delegated && supervisorRuntimeGOOS == "darwin" && supervisorLaunchdActive(launchdLabel)
	if st.exeErr != nil && !delegated && !systemdManaged && !launchdManaged {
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
		printUnreadableSupervisorRestartError(stderr, st.pid, st.exeErr)
		return 1, false
	}
	if !recordDriftRestartAttempt(driftRestartHistoryPath(), driftRestartLoopMax, driftRestartLoopWindow, time.Now()) {
		fmt.Fprintln(stderr, "error: supervisor restart loop detected (3 restarts in 60s); refusing further restarts. Investigate the stale state with 'gc trace' and consider 'gc stop --force'.") //nolint:errcheck // best-effort stderr
		return 1, false
	}
	spec := restartSpec{
		SystemdManaged: systemdManaged,
		LaunchdManaged: launchdManaged,
		PID:            st.pid,
		ExePath:        st.exePath,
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
		if msg := pollDelegatedRestartVerified(st.baseURL, st.pid, st.status.BuildID, commit, delegation, driftReadyTimeout); msg != "" {
			fmt.Fprintln(stdout)             //nolint:errcheck // best-effort stdout
			fmt.Fprintf(stderr, "%s\n", msg) //nolint:errcheck // best-effort stderr
			return 1, false
		}
	} else {
		// Wait for the new supervisor to come up.
		if err := PollReady(newHTTPSupervisorClient(st.baseURL), driftReadyTimeout); err != nil {
			fmt.Fprintln(stdout)                                                                                                                                                     //nolint:errcheck // best-effort stdout
			fmt.Fprintf(stderr, "error: supervisor restart timed out after %s; check '%s' for details. Last known pid=%d.\n", driftReadyTimeout, supervisorStatusGuidance(), st.pid) //nolint:errcheck // best-effort stderr
			return 1, false
		}
	}
	fmt.Fprintf(stdout, " ready (%s).\n", humanizeReadyDuration(time.Since(t0))) //nolint:errcheck // best-effort stdout

	// Re-print the Supervisor: line so the operator's last memory
	// is of the post-restart state, not the drift report.
	newPID, newStatus, identityErr := awaitRestartedSupervisorIdentity(st.baseURL, driftReadyTimeout)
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

// readDaemonAutoRestart loads city.toml's [daemon].auto_restart_on_drift
// setting. Returns true (the safe default) when the config can't be
// loaded — startup-blocking config errors are a separate concern and
// shouldn't piggy-back on the drift path.
func readDaemonAutoRestart(cityPath string) bool {
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := config.Load(fsys.OSFS{}, tomlPath)
	if err != nil {
		return true
	}
	return cfg.Daemon.AutoRestartOnDriftEnabled()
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
