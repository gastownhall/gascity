package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/template"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/processgroup"
	"github.com/gastownhall/gascity/internal/searchpath"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/tailfile"
	"github.com/spf13/cobra"
)

var (
	ensureSupervisorRunningHook              = ensureSupervisorRunning
	reloadSupervisorHook                     = reloadSupervisor
	supervisorAliveHook                      = supervisorAlive
	unloadSupervisorServiceHook              = unloadSupervisorService
	verifySupervisorServiceStoppedHook       = verifySupervisorServiceStopped
	supervisorReadyTimeout                   = 15 * time.Second
	supervisorReadyPollInterval              = 100 * time.Millisecond
	supervisorSystemdWarmRefreshStopTimeout  = 5 * time.Second
	supervisorSystemdWarmRefreshPollInterval = 100 * time.Millisecond
	// supervisorLaunchdStopTimeout is how long launchd typically needs to
	// drop a booted-out job. The absence poll honors the caller's
	// --wait-timeout deadline rather than this value; it documents the
	// expected budget and is what tests pin when they exercise caller
	// deadlines shorter than it.
	supervisorLaunchdStopTimeout      = 45 * time.Second
	supervisorLaunchdStopPollInterval = 250 * time.Millisecond
	supervisorLaunchctlRun            = func(args ...string) error {
		return exec.Command("launchctl", args...).Run()
	}
	// supervisorLaunchdLoaded probes whether a launchd job is still
	// registered. It is deliberately tri-state: a failing `launchctl
	// print` is not proof the job is gone. Absence is reported only on a
	// positive not-found signal; any other failure returns
	// (false, false), meaning "unknown".
	supervisorLaunchdLoaded = func(label string) (loaded bool, absent bool, detail string) {
		out, err := exec.Command("launchctl", "print", supervisorLaunchdServiceTarget(label)).CombinedOutput()
		detail = strings.TrimSpace(string(out))
		if err == nil {
			return true, false, detail
		}
		return false, launchdPrintReportsNotFound(err, detail), detail
	}
	supervisorLaunchdActive = func(label string) bool {
		out, err := exec.Command("launchctl", "print", supervisorLaunchdServiceTarget(label)).Output()
		return err == nil && launchdPrintReportsRunning(out)
	}
	// supervisorLaunchdDisabled reports whether launchd holds a persistent
	// disable override for the label. `gc supervisor stop` writes one with
	// `launchctl disable`, and it survives logout and reboot until
	// `launchctl enable` clears it, so a supervisor that answers its socket
	// is not proof the machine stays supervised. Tri-state like
	// supervisorLaunchdLoaded: known is false when launchd cannot be asked.
	supervisorLaunchdDisabled = func(label string) (disabled bool, known bool) {
		out, err := exec.Command("launchctl", "print-disabled", supervisorLaunchdDomain()).Output()
		if err != nil {
			return false, false
		}
		return launchdPrintDisabledReportsDisabled(string(out), label)
	}
	// supervisorLaunchctlGetenv reads a value from `launchctl getenv` on
	// macOS so users can set per-domain env (e.g. GC_DOLT_LOGLEVEL) and
	// have it flow into the supervisor's launchd plist. Returns "" on
	// non-Darwin or when the key is unset / launchctl is unavailable.
	supervisorLaunchctlGetenv = func(key string) string {
		if supervisorRuntimeGOOS != "darwin" {
			return ""
		}
		out, err := exec.Command("launchctl", "getenv", key).Output()
		if err != nil {
			return ""
		}
		val := strings.TrimSuffix(string(out), "\n")
		return strings.TrimSuffix(val, "\r")
	}
	supervisorSystemctlRun = func(args ...string) error {
		return exec.Command("systemctl", args...).Run()
	}
	supervisorSystemctlActive = func(service string) bool {
		return exec.Command("systemctl", "--user", "is-active", "--quiet", service).Run() == nil
	}
	// supervisorSystemctlMainPID reads the MainPID systemd tracks for a user
	// unit, so ownership checks can compare it against the live supervisor
	// PID without re-deriving process-tree membership. Returns (0, false)
	// when the unit is unknown to systemd or the property can't be read
	// (mirrors supervisorLingerEnabled's exec.Command(...).Output() shape).
	supervisorSystemctlMainPID = func(service string) (int, bool) {
		out, err := exec.Command("systemctl", "--user", "show", service, "--property=MainPID", "--value").Output()
		if err != nil {
			return 0, false
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			return 0, false
		}
		return pid, true
	}
	// The system-scope twins below exist because a supervisor may be owned by
	// a system unit instead of a user unit (city-8xj7). They are separate seams
	// rather than a scope parameter on the user-scope functions: the user-scope
	// ones are stubbed by existing tests, and threading a scope argument
	// through them would silently redefine what those stubs mean. A host with
	// no system unit answers "absent" from LoadState and never reaches the
	// active/MainPID probes.
	supervisorSystemctlSystemUnitExists = func(service string) bool {
		out, err := exec.Command("systemctl", "show", service, "--property=LoadState", "--value").Output()
		if err != nil {
			return false
		}
		// "not-found" (no such unit) and "masked" (deliberately disabled) are
		// both "not a unit that owns anything"; anything else means a real
		// unit definition was loaded.
		state := strings.TrimSpace(string(out))
		return state != "" && state != "not-found" && state != "masked"
	}
	supervisorSystemctlSystemActive = func(service string) bool {
		return exec.Command("systemctl", "is-active", "--quiet", service).Run() == nil
	}
	supervisorSystemctlSystemMainPID = func(service string) (int, bool) {
		out, err := exec.Command("systemctl", "show", service, "--property=MainPID", "--value").Output()
		if err != nil {
			return 0, false
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			return 0, false
		}
		return pid, true
	}
	// supervisorSystemctlUserAvailable probes whether a per-user systemd
	// instance is reachable. `systemctl --user show-environment` exits
	// non-zero when there is no user manager (e.g. running as a service
	// account without `loginctl enable-linger`, or inside a minimal
	// container). The check goes through supervisorSystemctlRun so the
	// existing test seam keeps working: tests that stub
	// supervisorSystemctlRun automatically see the user manager as
	// available.
	supervisorSystemctlUserAvailable = func() bool {
		return supervisorSystemctlRun("--user", "show-environment") == nil
	}
	// supervisorLoginctlRun enables systemd user lingering via loginctl.
	// Exposed as a package var so tests stub it instead of spawning
	// loginctl. Enabling linger for one's own account is permitted without
	// root on default polkit configurations.
	supervisorLoginctlRun = func(args ...string) error {
		return exec.Command("loginctl", args...).Run()
	}
	// supervisorLingerEnabled reports whether systemd lingering is already
	// enabled for the given user, so a reinstall does not re-run
	// enable-linger or warn spuriously. Returns false when loginctl is
	// unavailable or the user manager cannot be queried.
	supervisorLingerEnabled = func(user string) bool {
		out, err := exec.Command("loginctl", "show-user", user, "--property=Linger", "--value").Output()
		if err != nil {
			return false
		}
		return strings.TrimSpace(string(out)) == "yes"
	}
	supervisorRunningPreserveSignalReady                = runningSupervisorPreserveSignalReady
	supervisorProcRoot                                  = "/proc"
	supervisorProcReadDir                               = os.ReadDir
	supervisorProcReadFile                              = os.ReadFile
	supervisorParentPID                                 = pidutil.ParentPID
	supervisorGetpgid                                   = platformGetpgid
	supervisorGetpgrp                                   = platformGetpgrp
	supervisorKill                                      = platformKill
	supervisorProcessGroupPollPeriod                    = 20 * time.Millisecond
	supervisorRuntimeGOOS                               = goruntime.GOOS
	supervisorWorkspaceServiceCleanupWarnings io.Writer = os.Stderr
	// supervisorInstallForce is set true by --force on 'gc supervisor install'.
	// It permits overwriting an existing service unit that references a
	// different gc binary. Exposed as a var so tests can override it directly.
	supervisorInstallForce bool

	// supervisorServiceManagerActive reports whether the platform service
	// manager (launchd on macOS, systemd --user on Linux) considers the
	// supervisor running. Fallback liveness signal when the control-socket
	// ping fails (gascity#2984). With GC_SUPERVISOR_SYSTEMD_UNIT set, the
	// delegated unit is the only authoritative service-manager signal —
	// gc's own user unit is irrelevant, and a system-scope unit (whose
	// socket is typically unreachable from the operator's shell) must not
	// be gated on per-user manager availability; the is-active probe
	// degrades to false on its own when the manager is unreachable.
	supervisorServiceManagerActive = func() bool {
		d, delegated, err := supervisorSystemdDelegation()
		if err != nil {
			// Invalid scope: report nothing rather than probing a unit the
			// operator did not configure; lifecycle commands surface the
			// configuration error itself.
			return false
		}
		if delegated {
			return delegatedUnitActive(d)
		}
		switch supervisorRuntimeGOOS {
		case "darwin":
			return supervisorLaunchdActive(supervisorLaunchdLabel())
		case "linux":
			if !supervisorSystemctlUserAvailable() {
				return false
			}
			return supervisorSystemctlActive(supervisorSystemdServiceName())
		default:
			return false
		}
	}
	// supervisorAPIReachable reports whether the supervisor HTTP API answers
	// on its configured loopback address. Complements the service-manager
	// signal for supervisors not managed by launchd/systemd (gascity#2984).
	supervisorAPIReachable = func() bool {
		cfg, err := supervisorLoadConfig(supervisor.ConfigPath())
		if err != nil {
			return false
		}
		// Normalize wildcard binds to loopback before dialing, mirroring
		// cmd_service.go: a 0.0.0.0/:: bind is not itself a dialable address
		// (and 0.0.0.0 GETs fail on macOS).
		bind := cfg.Supervisor.BindOrDefault()
		switch bind {
		case "", "0.0.0.0":
			bind = "127.0.0.1"
		case "::", "[::]":
			bind = "::1"
		}
		url := fmt.Sprintf("http://%s/v0/cities",
			net.JoinHostPort(bind, strconv.Itoa(cfg.Supervisor.PortOrDefault())))
		client := &http.Client{Timeout: 750 * time.Millisecond}
		resp, err := client.Get(url)
		if err != nil {
			return false
		}
		defer resp.Body.Close() //nolint:errcheck
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}
)

const supervisorServiceFileMode os.FileMode = 0o600

type supervisorWorkspaceServiceProcess struct {
	pid  int
	pgid int
	name string
}

type supervisorWorkspaceServiceCleanupScope struct {
	gcHome    string
	cityPaths map[string]string
}

// launchdPrintNotFoundExitCode is the status `launchctl print` exits
// with when the requested service does not exist in the domain.
const launchdPrintNotFoundExitCode = 113

// exitCoder is any error carrying a process exit status. *exec.ExitError
// satisfies it, so classifying through the interface keeps the real
// launchctl path unchanged while letting tests supply an exit status
// without spawning a subprocess.
type exitCoder interface{ ExitCode() int }

// launchdPrintReportsNotFound reports whether a failed `launchctl print`
// positively proves the service is absent, rather than having failed for
// an unrelated reason (no Aqua session, permission denied, launchctl
// unavailable). Only a not-found signal counts as proof of absence.
func launchdPrintReportsNotFound(err error, detail string) bool {
	var ec exitCoder
	if errors.As(err, &ec) && ec.ExitCode() == launchdPrintNotFoundExitCode {
		return true
	}
	return strings.Contains(detail, "Could not find service")
}

func launchdPrintReportsRunning(out []byte) bool {
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 3 && fields[0] == "state" && fields[1] == "=" && fields[2] == "running" {
			return true
		}
	}
	return false
}

// launchdPrintDisabledReportsDisabled reads one label's entry out of
// `launchctl print-disabled`. The value spelling changed across macOS
// releases ("=> true" on older systems, "=> disabled" on newer ones), so
// accept both. A label with no entry carries no override, which is a known
// answer, not an unknown one.
func launchdPrintDisabledReportsDisabled(out, label string) (disabled bool, known bool) {
	quoted := `"` + label + `"`
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		name, value, ok := strings.Cut(line, "=>")
		if !ok || strings.TrimSpace(name) != quoted {
			continue
		}
		value = strings.TrimSpace(value)
		return value == "true" || value == "disabled", true
	}
	return false, true
}

// supervisorLaunchdSupervisionWarning returns why launchd is not supervising
// this machine. Process liveness alone hides the failure the stop path
// creates: a foreground supervisor answers every probe while the launchd
// agent stays disabled, so the next logout leaves the city unrun.
//
// It returns "" when launchd is supervising, and also when the host is not
// macOS, when no agent plist is installed, when the plist cannot be read, and
// when launchd cannot be asked: status reports only a problem it found, and
// does not guess about an agent it cannot inspect. socketAlive reports
// whether a supervisor answers the control socket; together with the plist
// it decides the remedy the warning names.
func supervisorLaunchdSupervisionWarning(socketAlive bool) string {
	if supervisorRuntimeGOOS != "darwin" {
		return ""
	}
	plist, err := os.ReadFile(supervisorLaunchdPlistPath())
	if err != nil {
		return ""
	}
	label := supervisorLaunchdLabel()
	if disabled, known := supervisorLaunchdDisabled(label); known && disabled {
		return fmt.Sprintf("launchd agent %s is disabled; it will not start after logout or reboot. %s",
			label, supervisorLaunchdRemedy(string(plist), socketAlive, "Run 'gc supervisor start' to clear the override"))
	}
	if _, absent, _ := supervisorLaunchdLoaded(label); absent {
		return fmt.Sprintf("launchd agent %s is not loaded; it will not restart if the supervisor exits. %s",
			label, supervisorLaunchdRemedy(string(plist), socketAlive, "Run 'gc supervisor start' to load it"))
	}
	return ""
}

// supervisorLaunchdRemedy names the commands that put the agent back under
// launchd. Only `gc supervisor start` enables, loads, and kickstarts the
// installed job, and only when no supervisor answers the control socket (it
// refuses while one does) and the plist runs this gc (otherwise it starts
// this gc outside launchd). So a live supervisor is stopped first, with
// --wait because a plain stop returns before the supervisor has exited, and
// a plist that runs another gc is rewritten by `install --force`, which
// enables, loads, and kickstarts the job itself. A plain
// `gc supervisor install` is never the remedy: with the plist unchanged and
// a supervisor alive it returns before enabling the job. When this gc's own
// path cannot be resolved, start fails and says why, so the start remedy
// stands.
func supervisorLaunchdRemedy(plist string, socketAlive bool, startRemedy string) string {
	stopFirst := ""
	if socketAlive {
		stopFirst = "'gc supervisor stop --wait' then "
	}
	if gcPath, err := os.Executable(); err == nil {
		if binary := supervisorLaunchdPlistBinary(plist); !supervisorSameBinary(binary, gcPath) {
			return fmt.Sprintf("It runs %s, not this gc; run %s'%s supervisor install --force' to make it run this gc and put it back under launchd",
				binary, stopFirst, shellQuotePath(gcPath))
		}
	}
	if socketAlive {
		return "Run " + stopFirst + "'gc supervisor start' to put it back under launchd"
	}
	return startRemedy
}

// supervisorLaunchdPlistBinary is the gc binary a launchd plist runs, or a
// placeholder naming the problem when its ProgramArguments cannot be read.
// The placeholder never matches a real binary, so callers comparing it
// against this gc treat an unreadable plist as another gc's.
func supervisorLaunchdPlistBinary(plist string) string {
	if binary := supervisorLaunchdPlistGCPath(plist); binary != "" {
		return binary
	}
	return "(unreadable ProgramArguments)"
}

func cleanupSupervisorWorkspaceServicesForWarmRefresh(gcHome string) error {
	scope, err := supervisorWorkspaceServiceCleanupScopeFromRegistry(gcHome)
	if err != nil {
		return err
	}
	return cleanupSupervisorWorkspaceServices(scope)
}

func cleanupSupervisorWorkspaceServicesForSupervisorStart(gcHome string) error {
	scope, err := supervisorWorkspaceServiceCleanupScopeFromRegistry(gcHome)
	if err != nil {
		return err
	}
	if supervisorRuntimeGOOS != "linux" {
		if len(scope.cityPaths) > 0 {
			warnSupervisorWorkspaceServiceCleanup("gc supervisor: workspace-service startup cleanup is not available on %s; after a non-graceful supervisor exit, stale workspace-service processes may keep sockets bound. Registered workspace-service roots: %s. Stop stale processes whose environment includes GC_SERVICE_STATE_ROOT under those roots, then restart those cities.\n", supervisorRuntimeGOOS, strings.Join(supervisorWorkspaceServiceStateRoots(scope), ", "))
		}
		return nil
	}
	if err := cleanupSupervisorWorkspaceServices(scope); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return nil
}

func warnSupervisorWorkspaceServiceCleanup(format string, args ...any) {
	if supervisorWorkspaceServiceCleanupWarnings == nil {
		return
	}
	fmt.Fprintf(supervisorWorkspaceServiceCleanupWarnings, format, args...) //nolint:errcheck // best-effort operator diagnostic
}

func supervisorWorkspaceServiceStateRoots(scope supervisorWorkspaceServiceCleanupScope) []string {
	roots := make([]string, 0, len(scope.cityPaths))
	for cityPath := range scope.cityPaths {
		roots = append(roots, citylayout.RuntimeServicesDir(cityPath))
	}
	sort.Strings(roots)
	return roots
}

// cleanupSupervisorWorkspaceServices terminates workspace-service processes
// owned by this supervisor's GC_HOME/registry scope. A second sweep with
// different matching rules (service-name + state-root + exact-argv +
// ppid 1) runs before every proxy_process spawn — see
// internal/workspacesvc/orphan_reap.go. Keep the two mechanisms in mind
// when changing either.
func cleanupSupervisorWorkspaceServices(scope supervisorWorkspaceServiceCleanupScope) error {
	procs, err := findSupervisorWorkspaceServiceProcesses(scope)
	if err != nil {
		return err
	}
	var errs []error
	for _, proc := range procs {
		if err := terminateProcessGroup(proc.pgid, 2*time.Second); err != nil {
			errs = append(errs, fmt.Errorf("stopping workspace service %q pid %d pgid %d: %w", proc.name, proc.pid, proc.pgid, err))
		}
	}
	return errors.Join(errs...)
}

func supervisorWorkspaceServiceCleanupScopeFromRegistry(gcHome string) (supervisorWorkspaceServiceCleanupScope, error) {
	scope := supervisorWorkspaceServiceCleanupScope{
		gcHome:    normalizePathForCompare(strings.TrimSpace(gcHome)),
		cityPaths: make(map[string]string),
	}
	if scope.gcHome == "" {
		return scope, errors.New("missing GC_HOME for workspace-service cleanup")
	}
	entries, err := supervisor.NewRegistry(supervisor.RegistryPath()).List()
	if err != nil {
		return scope, fmt.Errorf("reading supervisor registry for workspace-service cleanup: %w", err)
	}
	for _, entry := range entries {
		cityPath := normalizePathForCompare(strings.TrimSpace(entry.Path))
		if cityPath == "" {
			continue
		}
		scope.cityPaths[cityPath] = cityPath
	}
	return scope, nil
}

func findSupervisorWorkspaceServiceProcesses(scope supervisorWorkspaceServiceCleanupScope) ([]supervisorWorkspaceServiceProcess, error) {
	if strings.TrimSpace(scope.gcHome) == "" {
		return nil, errors.New("missing GC_HOME for workspace-service cleanup")
	}
	if len(scope.cityPaths) == 0 {
		return nil, nil
	}
	entries, err := supervisorProcReadDir(supervisorProcRoot)
	if err != nil {
		return nil, fmt.Errorf("reading /proc: %w", err)
	}
	seenPGID := make(map[int]supervisorWorkspaceServiceProcess)
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		env, err := supervisorProcReadFile(filepath.Join(supervisorProcRoot, entry.Name(), "environ"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				continue
			}
			continue
		}
		envMap := supervisorProcessEnvMap(env)
		if !supervisorWorkspaceServiceCandidateOwnedByScope(scope, envMap) {
			continue
		}
		pgid, err := supervisorGetpgid(pid)
		if err != nil {
			if errors.Is(err, syscall.ESRCH) {
				continue
			}
			errs = append(errs, fmt.Errorf("workspace service %q pid %d pgid: %w", envMap["GC_SERVICE_NAME"], pid, err))
			continue
		}
		confirmedEnv, err := supervisorProcReadFile(filepath.Join(supervisorProcRoot, entry.Name(), "environ"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				continue
			}
			continue
		}
		confirmedEnvMap := supervisorProcessEnvMap(confirmedEnv)
		if !supervisorWorkspaceServiceCandidateOwnedByScope(scope, confirmedEnvMap) ||
			!sameSupervisorWorkspaceServiceCandidate(envMap, confirmedEnvMap) {
			continue
		}
		if pgid <= 1 || pgid == supervisorGetpgrp() {
			warnSupervisorWorkspaceServiceCleanup("gc supervisor: skipping workspace service %q pid %d with unsafe process group %d; leaving it running\n", envMap["GC_SERVICE_NAME"], pid, pgid)
			continue
		}
		if _, ok := seenPGID[pgid]; !ok {
			seenPGID[pgid] = supervisorWorkspaceServiceProcess{
				pid:  pid,
				pgid: pgid,
				name: envMap["GC_SERVICE_NAME"],
			}
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	procs := make([]supervisorWorkspaceServiceProcess, 0, len(seenPGID))
	for _, proc := range seenPGID {
		procs = append(procs, proc)
	}
	sort.Slice(procs, func(i, j int) bool {
		return procs[i].pgid < procs[j].pgid
	})
	return procs, nil
}

func supervisorWorkspaceServiceCandidateOwnedByScope(scope supervisorWorkspaceServiceCleanupScope, envMap map[string]string) bool {
	if envMap["GC_SERVICE_SOCKET"] == "" || envMap["GC_SERVICE_NAME"] == "" || envMap["GC_SERVICE_STATE_ROOT"] == "" {
		return false
	}
	return supervisorWorkspaceServiceOwnedByScope(scope, envMap)
}

func sameSupervisorWorkspaceServiceCandidate(before, after map[string]string) bool {
	for _, key := range []string{
		"GC_HOME",
		"GC_CITY_PATH",
		"GC_SERVICE_NAME",
		"GC_SERVICE_STATE_ROOT",
		"GC_SERVICE_SOCKET",
	} {
		if before[key] != after[key] {
			return false
		}
	}
	return true
}

func supervisorWorkspaceServiceOwnedByScope(scope supervisorWorkspaceServiceCleanupScope, envMap map[string]string) bool {
	envHome := normalizePathForCompare(strings.TrimSpace(envMap["GC_HOME"]))
	if envHome == "" || envHome != scope.gcHome {
		return false
	}
	cityPath := normalizePathForCompare(strings.TrimSpace(envMap["GC_CITY_PATH"]))
	if cityPath == "" {
		return false
	}
	cityPath, ok := scope.cityPaths[cityPath]
	if !ok {
		return false
	}
	stateRoot := strings.TrimSpace(envMap["GC_SERVICE_STATE_ROOT"])
	if stateRoot == "" {
		return false
	}
	return pathWithinOrSame(stateRoot, citylayout.RuntimeServicesDir(cityPath))
}

func supervisorProcessEnvMap(data []byte) map[string]string {
	env := make(map[string]string)
	for _, item := range bytes.Split(data, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		key, value, ok := bytes.Cut(item, []byte("="))
		if !ok {
			continue
		}
		env[string(key)] = string(value)
	}
	return env
}

func terminateProcessGroup(pgid int, timeout time.Duration) error {
	return processgroup.Terminate(pgid, timeout, processgroup.Options{
		Kill:           supervisorKill,
		CurrentGroupID: supervisorGetpgrp,
		PollPeriod:     supervisorProcessGroupPollPeriod,
	})
}

func newSupervisorRunCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run the machine-wide supervisor in the foreground",
		Long: `Run the machine-wide supervisor in the foreground.

This is the canonical long-running control loop. It reads ~/.gc/cities.toml
for registered cities, manages them from one process, and hosts the shared
API server.

Output is teed into ~/.gc/supervisor.log so 'gc supervisor logs' works
regardless of how the supervisor was invoked. Set GC_SUPERVISOR_LOG_TEE=0
in the supervisor's environment to disable the tee when the service manager
already captures output (e.g. a hand-managed systemd unit with
StandardOutput=journal).`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doSupervisorRun(stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
}

// runSupervisorFunc is the run-loop entry point invoked by
// doSupervisorRun. Indirection enables tests to substitute a no-op
// loop so pre-loop setup (defaultSupervisorBeadsActor) is observable
// without launching the real long-running supervisor.
var runSupervisorFunc = runSupervisor

func doSupervisorRun(stdout, stderr io.Writer) int {
	if err := refuseSupervisorOnWorkerSite(); err != nil {
		fmt.Fprintf(stderr, "gc supervisor run: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	warnSupervisorIsInit(stderr)
	defaultSupervisorBeadsActor()
	return runSupervisorFunc(stdout, stderr)
}

// supervisorGetpid is os.Getpid; tests replace it to exercise the PID 1
// warning without running as init.
var supervisorGetpid = os.Getpid

// supervisorInitWarning is the line warnSupervisorIsInit writes.
const supervisorInitWarning = "gc supervisor run: warning: running as PID 1. " +
	"gc does not reap orphaned child processes, so bd and dolt processes whose parent exits " +
	"stay as zombies until the process limit stops gc from forking. " +
	"Run gc under an init that reaps them, such as `tini -- gc supervisor run` or `docker run --init`."

// warnSupervisorIsInit writes supervisorInitWarning when this process is
// PID 1, as when `gc supervisor run` is a container's entrypoint with no
// init. Orphans reparent to PID 1, and gc never waits on processes it did
// not start, so each one stays a zombie and holds a PID until the cgroup or
// ulimit cap is reached (#4308). contrib/k8s/Dockerfile.controller runs gc
// under tini for this reason; the warning makes a hand-built image that
// skips the init visible at startup instead of hours later.
func warnSupervisorIsInit(stderr io.Writer) {
	if supervisorGetpid() != 1 {
		return
	}
	fmt.Fprintln(stderr, supervisorInitWarning) //nolint:errcheck // best-effort stderr
}

// defaultSupervisorBeadsActor sets BEADS_ACTOR=controller in this
// process's env when the operator has not already set a value.
//
// bd hooks (.beads/hooks/on_create, on_update, on_close) are spawned
// from the supervisor process and forward events via `gc event emit`
// subprocesses that inherit this process's env. Without this default,
// eventActor() walks the GC_ALIAS → GC_AGENT → GC_SESSION_ID →
// BEADS_ACTOR chain (all unset in a fresh supervisor) and lands on the
// "human" fallback, mis-attributing every dispatcher-issued
// tracking-bead create/update/close.
//
// applyControllerBdEnv (cmd/gc/bd_env.go) covers BEADS_ACTOR for the
// env map handed to spawned bd commands; this covers the
// process-env path the hook subprocesses inherit. The two paths are
// independent and both are required for full controller attribution.
//
// Order-exec subprocesses still override BEADS_ACTOR to "order:<name>"
// via orderExecEnv (cmd/gc/order_store.go) before exec, so per-order
// attribution is preserved.
func defaultSupervisorBeadsActor() {
	if strings.TrimSpace(os.Getenv("BEADS_ACTOR")) == "" {
		_ = os.Setenv("BEADS_ACTOR", "controller")
	}
}

// doSupervisorStart is `gc supervisor start` without JSON output.
func doSupervisorStart(stdout, stderr io.Writer) int {
	return doSupervisorStartJSON(stdout, stderr, false)
}

// doSupervisorStartJSON is `gc supervisor start`: a supervisor that is
// already running is reported, with exit status 1.
func doSupervisorStartJSON(stdout, stderr io.Writer, jsonOut bool) int {
	return startBareSupervisor(stdout, stderr, jsonOut, false)
}

// startBareSupervisor forks `gc supervisor run` and waits for it to answer
// on its control socket. joinRunning says what a supervisor that is already
// running — found at once, or once an instance holding the lock finished
// starting — means: success for a caller that only needs one running, or the
// operator-facing "already running" failure.
func startBareSupervisor(stdout, stderr io.Writer, jsonOut, joinRunning bool) int {
	if err := refuseSupervisorOnWorkerSite(); err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	delegation, delegated, err := supervisorSystemdDelegation()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if delegated {
		return delegatedSupervisorStart(delegation, stdout, stderr, jsonOut)
	}
	if msg, blocked := bareSupervisorHomeOverrideError(); blocked {
		fmt.Fprintf(stderr, "gc supervisor start: %s\n", msg) //nolint:errcheck // best-effort stderr
		return 1
	}
	alreadyRunning := func(pid int) int {
		if joinRunning {
			return 0
		}
		fmt.Fprintf(stderr, "gc supervisor start: supervisor already running (PID %d)\n", pid) //nolint:errcheck // best-effort stderr
		return 1
	}
	// The real probe, not supervisorAliveHook: tests stub the hook to model
	// the supervisor this start forks, and this check must still see one
	// that is really running.
	if pid := supervisorAlive(); pid != 0 {
		return alreadyRunning(pid)
	}
	pid, err := awaitSupervisorLockOrInstance()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if pid != 0 {
		return alreadyRunning(pid)
	}

	gcPath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: finding executable: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if supervisorRuntimeGOOS == "darwin" {
		if handled, code := startSupervisorViaInstalledLaunchd(supervisorStartLaunchdPlistPath(), gcPath, stdout, stderr, jsonOut); handled {
			return code
		}
	}
	if refuseForkedSupervisorTmuxSocketDirMove(supervisorRuntimeGOOS, stderr) {
		return 1
	}

	logPath := supervisorLogPath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: creating log dir: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: opening log: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	defer logFile.Close() //nolint:errcheck // best-effort cleanup

	child := exec.Command(gcPath, "supervisor", "run")
	child.SysProcAttr = backgroundSysProcAttr()
	child.Stdin = nil
	child.Stdout = logFile
	child.Stderr = logFile
	child.Env = supervisorForkEnv(os.Environ())
	disableProductMetricsForChild(child)

	if warning := supervisorPreForkOwnershipWarning(); warning != "" {
		fmt.Fprintln(stderr, warning) //nolint:errcheck // best-effort stderr
	}

	if err := child.Start(); err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	return waitForStartedSupervisor(stdout, stderr, jsonOut, "see "+logPath, exited)
}

// supervisorStartLaunchdPlistPath locates the installed launchd plist for
// gc supervisor start. Overridable for tests. It resolves through
// supervisorLaunchdPlistPath at call time, so redirecting that seam covers
// start too.
var supervisorStartLaunchdPlistPath = func() string { return supervisorLaunchdPlistPath() }

// startSupervisorViaInstalledLaunchd starts the installed launchd job
// instead of forking a detached supervisor (#6966). A forked supervisor runs
// outside launchd's KeepAlive and inherits the caller's whole shell
// environment rather than the plist's filtered EnvironmentVariables, so
// provider credentials the operator kept out of the service would reach
// every agent session.
//
// It returns handled=false, and the caller forks this gc as before, when no
// plist is installed; when the plist launches a different (or unparseable)
// gc binary than gcPath, since starting that job would run another gc
// installation; and when launchctl cannot start the job (no GUI session over
// SSH or in CI), matching ensureSupervisorRunning's fork fallback. Each
// fallback except the first prints a warning naming the fix.
func startSupervisorViaInstalledLaunchd(plistPath, gcPath string, stdout, stderr io.Writer, jsonOut bool) (handled bool, code int) {
	content, err := os.ReadFile(plistPath)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(stderr, "gc supervisor start: warning: reading launchd plist %s: %v; starting the supervisor outside launchd\n", plistPath, err) //nolint:errcheck // best-effort stderr
		}
		return false, 0
	}
	label := supervisorLaunchdLabel()
	plistBinary := supervisorLaunchdPlistBinary(string(content))
	if !supervisorSameBinary(plistBinary, gcPath) {
		fmt.Fprintf(stderr, "gc supervisor start: warning: launchd service %q runs %s, not this gc (%s); starting this gc outside launchd. Run '%s supervisor install --force' to make the service run this gc.\n", label, plistBinary, gcPath, shellQuotePath(gcPath)) //nolint:errcheck // best-effort stderr
		return false, 0
	}
	// The supervisor is not running (checked by the caller), so a loaded
	// but stopped job can be unloaded safely before a clean load+kickstart.
	_ = supervisorLaunchctlRun("unload", plistPath)
	if err := loadAndStartSupervisorLaunchd(plistPath, label); err != nil {
		fmt.Fprintf(stderr, "gc supervisor start: warning: could not start launchd service %q (%v); starting the supervisor outside launchd instead. It will not be restarted by launchd and inherits this shell's environment, including provider credentials unless %s=1 is set.\n", label, err, supervisorOmitProviderCredsEnv) //nolint:errcheck // best-effort stderr
		return false, 0
	}
	return true, waitForStartedSupervisor(stdout, stderr, jsonOut, "check 'launchctl print "+supervisorLaunchdServiceTarget(label)+"' and "+supervisorLogPath(), nil)
}

// waitForStartedSupervisor waits for a just-started supervisor to answer on
// its control socket and reports the result. failureHint tells the operator
// where to look when it never becomes ready. exited, when non-nil, delivers
// the forked supervisor's exit: a supervisor that exits during startup (its
// API port in use, a config error) fails the start at once with the exit and
// the tail of supervisor.log, rather than after supervisorReadyTimeout spent
// polling the socket of a process that is gone.
func waitForStartedSupervisor(stdout, stderr io.Writer, jsonOut bool, failureHint string, exited <-chan error) int {
	deadline := time.NewTimer(supervisorReadyTimeout)
	defer deadline.Stop()
	for {
		if pid := supervisorAliveHook(); pid != 0 {
			if jsonOut {
				return writeLifecycleActionJSONOrExit(stdout, stderr, "gc supervisor start", lifecycleActionJSON{
					Command:       "supervisor start",
					Action:        "start",
					Message:       "Supervisor started.",
					SupervisorPID: pid,
				})
			}
			fmt.Fprintf(stdout, "Supervisor started (PID %d)\n", pid) //nolint:errcheck // best-effort stdout
			printDashboardStartHint(stdout)
			return 0
		}
		select {
		case err := <-exited:
			if supervisorInstanceLockHeld() {
				// Another instance holds the single-instance lock — a
				// concurrent start won the race and this child stood down.
				// Its readiness is what this start waits for now.
				exited = nil
				continue
			}
			status := "exit status 0"
			if err != nil {
				status = err.Error()
			}
			fmt.Fprintf(stderr, "gc supervisor start: supervisor exited before it became ready (%s); %s\n", status, failureHint) //nolint:errcheck // best-effort stderr
			if tail := supervisorLogTail(supervisorLogPath(), supervisorStartFailureLogLines); tail != "" {
				fmt.Fprintf(stderr, "last lines of %s:\n%s", supervisorLogPath(), tail) //nolint:errcheck // best-effort stderr
			}
			return 1
		case <-deadline.C:
			fmt.Fprintf(stderr, "gc supervisor start: supervisor did not become ready; %s\n", failureHint) //nolint:errcheck // best-effort stderr
			return 1
		case <-time.After(supervisorReadyPollInterval):
		}
	}
}

// supervisorInstanceLockHeld reports whether some supervisor instance holds
// the single-instance lock. A variable so tests can model a concurrent start.
var supervisorInstanceLockHeld = func() bool {
	free, err := tryAcquireSupervisorLock()
	return err != nil || !free
}

// tryAcquireSupervisorLock probes the single-instance lock: free reports
// whether it could be taken (and was released again at once). err is a
// failure to open or lock the file other than another holder. A variable so
// tests can model a holder.
var tryAcquireSupervisorLock = func() (free bool, err error) {
	lock, err := acquireSupervisorLock()
	if errors.Is(err, errSupervisorLockHeld) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	lock.Close() //nolint:errcheck // release probe lock
	return true, nil
}

// awaitSupervisorLockOrInstance resolves a start that found no supervisor
// answering on the control socket. A held single-instance lock then means an
// instance is between taking the lock and binding its socket — starting up,
// or shutting down after it closed the socket — so rather than fail, it waits
// up to supervisorReadyTimeout for that instance to either answer (its PID
// is returned) or let go of the lock (0 is returned, and the caller starts
// its own).
func awaitSupervisorLockOrInstance() (int, error) {
	deadline := time.Now().Add(supervisorReadyTimeout)
	for {
		free, err := tryAcquireSupervisorLock()
		if err != nil {
			return 0, err
		}
		if free {
			return 0, nil
		}
		if pid := supervisorAliveHook(); pid != 0 {
			return pid, nil
		}
		if !time.Now().Before(deadline) {
			return 0, fmt.Errorf("supervisor already running: another instance holds the supervisor lock but its control socket did not answer within %s; see %s", supervisorReadyTimeout, supervisorLogPath())
		}
		time.Sleep(supervisorReadyPollInterval)
	}
}

// supervisorStartFailureLogLines is how much of supervisor.log a failed start
// echoes: the startup lines of the instance that just exited.
const supervisorStartFailureLogLines = 20

// supervisorLogTailBytes bounds how much of the log supervisorLogTail reads.
const supervisorLogTailBytes = 64 << 10

// supervisorLogTail returns the last n lines of the log at path, each ending
// in a newline, or "" when it cannot be read. It reads at most the last
// supervisorLogTailBytes of the file.
func supervisorLogTail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close() //nolint:errcheck // read-only
	if info, err := f.Stat(); err == nil && info.Size() > supervisorLogTailBytes {
		if _, err := f.Seek(-supervisorLogTailBytes, io.SeekEnd); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, supervisorLogTailBytes))
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.SplitAfter(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "") + "\n"
}

// supervisorForkEnv derives the environment for a forked `gc supervisor run`
// child from the parent's own environment (typically an agent's tmux pane).
//
// The child must not inherit GC_SESSION_ID, nor a hook's GC_HOOK_DEADLINE,
// which would be stale for every hook it later runs. GC_SESSION_ID: once the launcher exits, the
// forked supervisor is reparented and proctable's orphan scan classifies any
// reparented process carrying an agent's GC_SESSION_ID as that agent's own
// runtime (ga-s434i0) — a bare `gc supervisor run` with no session of its own
// then becomes a kill target the next time that session bead pre-starts.
//
// Nor may it inherit the pane's demand-spawn keys
// (processenv.DemandSpawnEnvKeys): they describe that pane's spawn, and a
// supervisor carrying them starts a tmux server that holds them for every
// session it later starts.
//
// With GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1 in the parent environment the
// child also drops every provider-credential variable, the same opt-out the
// launchd plist and systemd unit honor (#6966).
//
// The child DOES carry supervisorPreserveSessionsOnSignalEnv=1 (added if
// absent, replaced in place if already present with a different value) so
// that if this process later ends up running under the systemd unit, a
// `systemctl restart` still preserves agent sessions on SIGTERM, matching
// the systemd-managed path's contract.
func supervisorForkEnv(parent []string) []string {
	env := make([]string, 0, len(parent)+1)
	preserveSet := false
	omitProviderCreds := false
	for _, kv := range parent {
		if kv == supervisorOmitProviderCredsEnv+"=1" {
			omitProviderCreds = true
		}
	}
	for _, kv := range parent {
		if strings.HasPrefix(kv, "GC_SESSION_ID=") || strings.HasPrefix(kv, hookDeadlineEnv+"=") || strings.HasPrefix(kv, beads.StoreOpenDeadlineEnv+"=") {
			continue
		}
		if key, _, ok := strings.Cut(kv, "="); ok && (processenv.IsDemandSpawnEnv(key) || (omitProviderCreds && isProviderCredentialEnv(key))) {
			continue
		}
		if strings.HasPrefix(kv, supervisorPreserveSessionsOnSignalEnv+"=") {
			env = append(env, supervisorPreserveSessionsOnSignalEnv+"=1")
			preserveSet = true
			continue
		}
		env = append(env, kv)
	}
	if !preserveSet {
		env = append(env, supervisorPreserveSessionsOnSignalEnv+"=1")
	}
	return env
}

// supervisorPreForkOwnershipWarning inspects whether a systemd user unit for
// gc's own supervisor is already installed and, if so, whether it is
// currently active. When the unit exists but is inactive, forking a bare
// supervisor process here silently stands the process up outside systemd's
// Restart= policy — this returns operator-facing text naming the unit,
// mentioning its Restart=always contract, and pointing at
// `systemctl --user reset-failed <unit>` (the standard remedy for a unit
// stuck inactive/failed) as well as `gc supervisor install` as the
// alternative that lets systemd own the process instead. Returns "" when no
// unit is installed, or the unit is already active.
func supervisorPreForkOwnershipWarning() string {
	if _, err := os.Stat(supervisorSystemdServicePath()); err != nil {
		return ""
	}
	unit := supervisorSystemdServiceName()
	if supervisorSystemctlActive(unit) {
		return ""
	}
	return fmt.Sprintf(
		"warning: gc's systemd unit %s is installed but not active; the supervisor being started now will NOT be owned by it and systemd's Restart=always will not apply. Run 'systemctl --user reset-failed %s && systemctl --user start %s' to let the unit take over, or run 'gc supervisor install' to reinstall it.",
		unit, unit, unit,
	)
}

// supervisorUnitOwnershipStatus reports how a live supervisor PID relates to
// the systemd unit that is supposed to own it, for `gc supervisor status` and
// the doctor check. Both scopes that can hold a supervisor unit are consulted —
// the per-user unit gc installs and a system-scope unit of the same name. Status
// is one of:
//   - "owned": a unit in either scope is installed and active, and the live
//     supervisor PID is its MainPID or a descendant of it (a wrapper such as
//     sg can be MainPID with gc as its child) — systemd's Restart=always is
//     protecting it.
//   - "outside_unit": a unit is installed but the live PID is neither its
//     MainPID nor a descendant of it: the unit is inactive, the supervisor was
//     forked from a tmux pane, or its parent exited and it was reparented —
//     the ga-s434i0 defect shape. Sitting in the unit's cgroup does not count,
//     because KillMode=process leaves such processes behind in it.
//   - "no_unit": no unit is installed in either scope; the supervisor is
//     intentionally unmanaged (e.g. `gc supervisor start` on a workstation
//     that never ran `gc supervisor install`).
//
// Scope is reported alongside Status. It matters to the operator because the
// remedy differs: a system-scope unit is managed by root's systemd and cannot
// be reclaimed with `systemctl --user start`. Before Scope existed the check
// consulted only the user scope, so a supervisor correctly owned by a system
// unit read as a permanent false "outside_unit" (city-8xj7) whose hint told
// the operator to start the user unit — which, with both units installed, is
// the two-unit crash loop city-5tas/city-irg6 exist to prevent.
//
// ProbeErr is set when the live PID's ancestry could not be read, so an
// "outside_unit" result is unverified rather than proven.
type supervisorUnitOwnershipStatus struct {
	Status     string
	Unit       string
	UnitActive bool
	UnitPID    int
	ProbeErr   error
	// Scope is "user" or "system" — which systemd scope Unit was found in.
	// Empty when Status is "no_unit".
	Scope string
}

// supervisorDetermineUnitOwnership resolves which systemd unit owns livePID by
// asking both scopes that can hold a supervisor unit: the per-user unit gc
// installs, and a system unit of the same name.
//
// The system scope is consulted because a host may install the supervisor as a
// system unit (root-owned, started at boot) rather than a user unit. In that
// shape the user-scope lookup alone finds no unit and reports "no_unit" — or,
// if a stale user unit file is still on disk, reports "outside_unit" against a
// unit that is not managing anything. Both are wrong: the process IS owned and
// IS protected by Restart=always, just by a unit gc does not install (city-8xj7).
//
// "no_unit" is returned only when neither scope has a unit. When units exist in
// both scopes and neither owns the process, an active unit outranks an inactive
// one: a unit that is running yet tracking a different PID is a live
// misconfiguration, while an inactive unit beside it is only a leftover file.
func supervisorDetermineUnitOwnership(livePID int) supervisorUnitOwnershipStatus {
	unit := supervisorSystemdServiceName()
	user := supervisorUserScopeOwnership(livePID, unit)
	system := supervisorSystemScopeOwnership(livePID, unit)

	// Whichever unit is actually protecting the process wins. The user scope is
	// tested first only because that is the scope gc installs into, so it is the
	// intended owner in the unlikely case both manage the same process.
	if user != nil && user.Status == "owned" {
		return *user
	}
	if system != nil && system.Status == "owned" {
		return *system
	}
	if user == nil && system == nil {
		return supervisorUnitOwnershipStatus{Status: "no_unit"}
	}
	// Neither owns it. Report an installed-and-active unit before an inactive
	// one, and then prefer gc's own user unit, so the message names the unit an
	// operator can act on rather than a stale leftover.
	if user != nil && user.UnitActive {
		return *user
	}
	if system != nil && system.UnitActive {
		return *system
	}
	if user != nil {
		return *user
	}
	return *system
}

// supervisorUserScopeOwnership reports what gc's per-user unit says about
// livePID, or nil when no user unit file is installed.
func supervisorUserScopeOwnership(livePID int, unit string) *supervisorUnitOwnershipStatus {
	if _, err := os.Stat(supervisorSystemdServicePath()); err != nil {
		return nil
	}
	if !supervisorSystemctlActive(unit) {
		return &supervisorUnitOwnershipStatus{Status: "outside_unit", Unit: unit, Scope: "user"}
	}
	pid, ok := supervisorSystemctlMainPID(unit)
	if !ok {
		pid = 0
	}
	owned, probeErr := supervisorProcessDescendsFrom(livePID, pid)
	if owned {
		return &supervisorUnitOwnershipStatus{Status: "owned", Unit: unit, UnitActive: true, UnitPID: pid, Scope: "user"}
	}
	return &supervisorUnitOwnershipStatus{Status: "outside_unit", Unit: unit, UnitActive: true, UnitPID: pid, ProbeErr: probeErr, Scope: "user"}
}

// supervisorSystemScopeOwnership reports what a system-scope unit of the same
// name says about livePID, or nil when there is no system unit to consult.
//
// The unit is looked up by name; `systemctl show` reports LoadState=not-found
// for a name with no system unit, which is how absence is detected without
// probing a fixed file path (a system unit can live in /etc/systemd/system or
// /usr/lib/systemd/system).
func supervisorSystemScopeOwnership(livePID int, unit string) *supervisorUnitOwnershipStatus {
	if !supervisorSystemctlSystemUnitExists(unit) {
		return nil
	}
	if !supervisorSystemctlSystemActive(unit) {
		return &supervisorUnitOwnershipStatus{Status: "outside_unit", Unit: unit, Scope: "system"}
	}
	pid, ok := supervisorSystemctlSystemMainPID(unit)
	if !ok {
		pid = 0
	}
	owned, probeErr := supervisorProcessDescendsFrom(livePID, pid)
	if owned {
		return &supervisorUnitOwnershipStatus{Status: "owned", Unit: unit, UnitActive: true, UnitPID: pid, Scope: "system"}
	}
	return &supervisorUnitOwnershipStatus{Status: "outside_unit", Unit: unit, UnitActive: true, UnitPID: pid, ProbeErr: probeErr, Scope: "system"}
}

// supervisorUnitAncestryMaxHops bounds the parent walk in
// supervisorProcessDescendsFrom. A wrapper ExecStart puts gc one or two hops
// below MainPID; the bound only guards against malformed /proc data.
const supervisorUnitAncestryMaxHops = 8

// supervisorProcessDescendsFrom reports whether pid is the ancestor itself or
// descends from it within supervisorUnitAncestryMaxHops parent hops. A
// process whose parent exited was reparented to init or to a subreaper such
// as systemd --user, so it no longer descends from the MainPID that started
// it. The walk stops at PID 1, and an ancestor of 1 or less never matches
// because it cannot be a unit's MainPID. A failed parent read ends the walk
// and is returned, because the answer is then unknown rather than false.
func supervisorProcessDescendsFrom(pid, ancestor int) (bool, error) {
	if pid <= 0 || ancestor <= 1 {
		return false, nil
	}
	for hops := 0; ; hops++ {
		if pid == ancestor {
			return true, nil
		}
		if pid <= 1 || hops == supervisorUnitAncestryMaxHops {
			return false, nil
		}
		parent, err := supervisorParentPID(pid)
		if err != nil {
			return false, fmt.Errorf("reading the parent of PID %d: %w", pid, err)
		}
		pid = parent
	}
}

func ensureSupervisorRunning(stdout, stderr io.Writer) int {
	delegation, delegated, err := supervisorSystemdDelegation()
	if err != nil {
		fmt.Fprintf(stderr, "gc: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if delegated {
		// The operator-managed unit owns install and start; never write
		// or load gc's own service files in delegated mode.
		if supervisorAliveHook() != 0 {
			return 0
		}
		// A bounded systemctl-start timeout is not terminal: fall through to
		// the same socket-then-fallback liveness check that confirms a late
		// start. Only an ordinary systemctl failure is terminal.
		if err := runDelegatedSystemctlTimeout(delegation, "start", delegatedSystemctlJobTimeout); err != nil && !isDelegatedSystemctlTimeout(err) {
			fmt.Fprintf(stderr, "gc: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if waitForSupervisorPID() != 0 {
			return 0
		}
		// The socket never answered — the expected state for a
		// system-scope unit under another uid. Trust the same fallback
		// evidence status does (unit active, then API) before calling
		// the start a failure.
		if delegatedLivenessWithoutSocket(delegation) != "" {
			return 0
		}
		// A delegated supervisor logs to the journal, not gc's fork-mode
		// log file — point readiness-timeout diagnostics at the unit.
		fmt.Fprintf(stderr, "gc: supervisor did not become ready after '%s'; check '%s'\n", delegation.commandHint("start"), delegation.commandHint("status")) //nolint:errcheck // best-effort stderr
		return 1
	}
	if msg, blocked := platformSupervisorHomeOverrideError(); blocked {
		// The override only blocks installing or starting a platform unit;
		// a supervisor that is already running needs neither.
		if supervisorAliveHook() != 0 {
			return 0
		}
		if !supervisorIsolatedHome() {
			fmt.Fprintf(stderr, "gc supervisor start: %s\n", msg) //nolint:errcheck // best-effort stderr
			return 1
		}
		// An isolated run gets a bare supervisor: a platform unit would
		// run under the real HOME, not the one this run isolates.
		return startBareSupervisor(stdout, stderr, false, true)
	}
	// Where there is no service manager to install into, go straight to the
	// supported lifecycle rather than attempting an install whose only
	// possible outcome is the unsupported error. This keeps the same order the
	// install path uses: an already-running supervisor satisfies the request,
	// and only its absence is worth starting one for. Starting unconditionally
	// would report "supervisor already running" as a failure of a call whose
	// contract is merely that a supervisor is running when it returns.
	if !supervisorServiceManagerAvailable() {
		if supervisorAliveHook() != 0 {
			return 0
		}
		return doSupervisorStart(stdout, stderr)
	}
	// Always regenerate the service file so upgrades pick up template
	// changes (e.g. PATH captured from the user's shell).
	if doSupervisorInstall(stdout, stderr) != 0 {
		if supervisorAlive() != 0 {
			return 0
		}
		// Fall back to bare start if install fails (e.g., unsupported OS).
		return startBareSupervisor(stdout, stderr, false, true)
	}
	if supervisorAliveHook() != 0 {
		return 0
	}
	return waitForSupervisorReady(stderr)
}

func platformSupervisorHomeOverrideError() (string, bool) {
	switch goruntime.GOOS {
	case "darwin", "linux":
	default:
		return "", false
	}
	envHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(envHome) == "" {
		return "", false
	}
	lookup, err := osuser.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		return "", false
	}
	if filepath.Clean(envHome) == filepath.Clean(lookup.HomeDir) {
		return "", false
	}
	return fmt.Sprintf("HOME override %q differs from the user home %q; platform supervisor requires the real HOME. Keep HOME unchanged and use GC_HOME for isolated runs", envHome, lookup.HomeDir), true
}

// supervisorIsolatedHomeEnv marks a run whose HOME is a deliberate throwaway
// (a test harness that must not read the operator's home) beside an explicit
// GC_HOME. Such a run may bare-start a supervisor under the overridden HOME;
// it still never installs a platform service unit.
const supervisorIsolatedHomeEnv = "GC_SUPERVISOR_ISOLATED_HOME"

// supervisorIsolatedHome reports whether this run opted into a bare
// supervisor under an overridden HOME: GC_SUPERVISOR_ISOLATED_HOME=1 with an
// explicit GC_HOME holding the supervisor's state. A GC_HOME naming the
// operator's default ~/.gc does not qualify: under the overridden HOME gc
// would put its lock and socket there instead of $XDG_RUNTIME_DIR/gc, miss the
// operator's running supervisor, and start a second one over the same
// registry.
func supervisorIsolatedHome() bool {
	if os.Getenv(supervisorIsolatedHomeEnv) != "1" {
		return false
	}
	gcHome := strings.TrimSpace(os.Getenv("GC_HOME"))
	if gcHome == "" {
		return false
	}
	lookup, err := osuser.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		return false
	}
	return pathutil.NormalizePathForCompare(gcHome) != pathutil.NormalizePathForCompare(filepath.Join(lookup.HomeDir, ".gc"))
}

// bareSupervisorHomeOverrideError is platformSupervisorHomeOverrideError for a
// bare (non-platform) supervisor start, which an isolated run may perform.
func bareSupervisorHomeOverrideError() (string, bool) {
	msg, blocked := platformSupervisorHomeOverrideError()
	if blocked && supervisorIsolatedHome() {
		return "", false
	}
	return msg, blocked
}

// supervisorSystemdExecStartBinary returns the gc binary path embedded in the
// ExecStart line of a systemd unit file, or "" if the line is absent or
// cannot be parsed. The path may be quoted (strconv.Quote format) or bare.
func supervisorSystemdExecStartBinary(unit string) string {
	const prefix = "ExecStart="
	for _, line := range strings.Split(unit, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		rest := strings.TrimPrefix(line, prefix)
		if len(rest) == 0 {
			return ""
		}
		if rest[0] == '"' {
			// Find the closing quote, honoring backslash escapes.
			i := 1
			for i < len(rest) {
				if rest[i] == '\\' {
					i += 2
					continue
				}
				if rest[i] == '"' {
					i++
					break
				}
				i++
			}
			unquoted, err := strconv.Unquote(rest[:i])
			if err != nil {
				return rest[:i]
			}
			return unquoted
		}
		// Unquoted: take up to the first space.
		if idx := strings.IndexByte(rest, ' '); idx >= 0 {
			return rest[:idx]
		}
		return rest
	}
	return ""
}

// supervisorLaunchdPlistGCPath returns the first ProgramArguments string
// (the gc binary path) from a launchd plist, or "" if not found.
func supervisorLaunchdPlistGCPath(plist string) string {
	idx := strings.Index(plist, "<key>ProgramArguments</key>")
	if idx < 0 {
		return ""
	}
	rest := plist[idx:]
	arrayStart := strings.Index(rest, "<array>")
	if arrayStart < 0 {
		return ""
	}
	rest = rest[arrayStart+len("<array>"):]
	strStart := strings.Index(rest, "<string>")
	if strStart < 0 {
		return ""
	}
	rest = rest[strStart+len("<string>"):]
	strEnd := strings.Index(rest, "</string>")
	if strEnd < 0 {
		return ""
	}
	raw := rest[:strEnd]
	// Reverse xmlEscape: apply multi-char entities before &amp; to avoid
	// double-unescaping sequences like &amp;lt;.
	r := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", "\"", "&apos;", "'", "&amp;", "&")
	return r.Replace(raw)
}

// supervisorSameBinary reports whether path a and path b refer to the same
// gc binary. It first compares cleaned string paths (handles both pointing
// at the same location), then falls back to inode comparison (handles one
// being a symlink to the other).
func supervisorSameBinary(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	return false
}

// supervisorInstallBinaryGuardResult classifies the gc binary an existing
// service file references relative to the binary running the install.
type supervisorInstallBinaryGuardResult int

const (
	// supervisorInstallBinaryAllowed: no binary recorded, or the same binary.
	supervisorInstallBinaryAllowed supervisorInstallBinaryGuardResult = iota
	// supervisorInstallBinaryDifferent: a different gc binary that still
	// exists on disk; overwriting it requires --force.
	supervisorInstallBinaryDifferent
	// supervisorInstallBinaryMissing: a gc binary that no longer exists
	// (uninstalled, unlinked, or upgraded away). The service manager can no
	// longer start it, so the file is replaceable without --force.
	supervisorInstallBinaryMissing
)

// supervisorInstallBinaryGuard classifies existingBinary, the gc path an
// installed service file launches, against currentBinary. A dangling symlink
// counts as missing because the service manager cannot exec it either.
func supervisorInstallBinaryGuard(existingBinary, currentBinary string) supervisorInstallBinaryGuardResult {
	if existingBinary == "" || supervisorSameBinary(existingBinary, currentBinary) {
		return supervisorInstallBinaryAllowed
	}
	if _, err := os.Stat(existingBinary); errors.Is(err, fs.ErrNotExist) {
		return supervisorInstallBinaryMissing
	}
	return supervisorInstallBinaryDifferent
}

// checkSupervisorInstallBinaryGuard applies supervisorInstallBinaryGuard for
// a non-forced install of the service file at path (kind is "plist" or
// "unit"). It reports false after explaining the refusal on stderr, and
// notes on stdout when a file pointing at a removed binary is being replaced.
func checkSupervisorInstallBinaryGuard(kind, path, existingBinary, currentBinary string, stdout, stderr io.Writer) bool {
	switch supervisorInstallBinaryGuard(existingBinary, currentBinary) {
	case supervisorInstallBinaryDifferent:
		fmt.Fprintf(stderr, //nolint:errcheck // best-effort stderr
			"gc supervisor install: existing %s %q references binary %q but the current gc binary resolves to %q; "+
				"refusing to overwrite a %s installed from a different binary. "+
				"Install gc to a stable location first (e.g. 'make install'), then rerun 'gc supervisor install'. "+
				"To override, pass --force.\n",
			kind, path, existingBinary, currentBinary, kind)
		return false
	case supervisorInstallBinaryMissing:
		fmt.Fprintf(stdout, //nolint:errcheck // best-effort stdout
			"gc supervisor install: existing %s %q references binary %q, which no longer exists; replacing it with %q.\n",
			kind, path, existingBinary, currentBinary)
	}
	return true
}

func waitForSupervisorPID() int {
	deadline := time.Now().Add(supervisorReadyTimeout)
	for {
		if pid := supervisorAliveHook(); pid != 0 {
			return pid
		}
		if !time.Now().Before(deadline) {
			return 0
		}
		time.Sleep(supervisorReadyPollInterval)
	}
}

// waitForSupervisorReady polls supervisorAlive until the configured timeout.
func waitForSupervisorReady(stderr io.Writer) int {
	if waitForSupervisorPID() != 0 {
		return 0
	}
	fmt.Fprintf(stderr, "gc: supervisor did not become ready; see %s\n", supervisorLogPath()) //nolint:errcheck // best-effort stderr
	return 1
}

// unloadSupervisorService stops the platform service without removing
// the unit file, so gc start can reload it later. It is a no-op when
// the platform unit/plist is not installed — this keeps unit tests that
// invoke the stop helper hermetic on machines where the service has
// never been registered. It reports command failures only; confirming
// the service actually went away is verifySupervisorServiceStopped's
// job, because launchd drops the job only once the process has exited.
// unloadSupervisorService stops the platform service. On a platform with no
// service manager it has nothing to stop and says so by returning nil: the
// supervisor there is a plain process the control endpoint already stopped,
// and reporting an error would turn the supported lifecycle into a failure.
func unloadSupervisorService() error {
	var errs []error
	switch goruntime.GOOS {
	case "darwin":
		path := supervisorLaunchdPlistPath()
		if _, err := os.Stat(path); err == nil {
			errs = append(errs, durablyStopSupervisorLaunchd(supervisorLaunchdLabel(), path)...)
		} else if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("stat launchd plist %s: %w", path, err))
		}
		_ = unloadLegacySupervisorLaunchd(false)
	case "linux":
		service := supervisorSystemdServiceName()
		path := supervisorSystemdServicePath()
		if _, err := os.Stat(path); err == nil {
			// A stop failure is only evidence of a stuck service when a
			// user manager is reachable at all. Without one the unit was
			// never running, so reporting failure would turn a no-op into
			// a spurious non-zero exit.
			if err := supervisorSystemctlRun("--user", "stop", service); err != nil && supervisorSystemctlUserAvailable() {
				errs = append(errs, fmt.Errorf("systemctl --user stop %s: %w", service, err))
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("stat systemd unit %s: %w", path, err))
		}
		_ = unloadLegacySupervisorSystemd(false)
	}
	return errors.Join(errs...)
}

func durablyStopSupervisorLaunchd(label, plistPath string) []error {
	target := supervisorLaunchdServiceTarget(label)
	var errs []error
	if err := supervisorLaunchctlRun("disable", target); err != nil {
		errs = append(errs, fmt.Errorf("launchctl disable %s: %w", target, err))
	}
	if err := supervisorLaunchctlRun("bootout", target); err != nil {
		if unloadErr := supervisorLaunchctlRun("unload", plistPath); unloadErr != nil {
			errs = append(errs, fmt.Errorf("launchctl bootout %s: %w", target, err))
			errs = append(errs, fmt.Errorf("launchctl unload %s: %w", plistPath, unloadErr))
		}
	}
	return errs
}

// verifySupervisorServiceStopped confirms the platform service is really
// gone after unloadSupervisorService ran. Callers pass their own deadline
// (the --wait-timeout budget) so the check shares that budget instead of
// adding a hidden one.
func verifySupervisorServiceStopped(deadline time.Time) error {
	if goruntime.GOOS != "darwin" {
		return nil
	}
	path := supervisorLaunchdPlistPath()
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat launchd plist %s: %w", path, err)
	}
	label := supervisorLaunchdLabel()
	return waitForSupervisorLaunchdAbsent(label, supervisorLaunchdServiceTarget(label), deadline)
}

// waitForSupervisorLaunchdAbsent polls until launchd positively reports
// the target is gone. A probe that merely fails is "unknown", not proof
// of absence, so it keeps polling and times out with the reason it could
// not confirm — an unverifiable teardown must never read as success.
func waitForSupervisorLaunchdAbsent(label, target string, deadline time.Time) error {
	var lastDetail string
	var lastLoaded bool
	for {
		loaded, absent, detail := supervisorLaunchdLoaded(label)
		if absent {
			return nil
		}
		lastLoaded = loaded
		if detail != "" {
			lastDetail = detail
		}
		if !time.Now().Before(deadline) {
			var err error
			if lastLoaded {
				err = fmt.Errorf("launchd target %s is still loaded after stop", target)
			} else {
				err = fmt.Errorf("launchd target %s could not be confirmed unloaded after stop", target)
			}
			if lastDetail != "" {
				err = fmt.Errorf("%w: %s", err, lastDetail)
			}
			return err
		}
		time.Sleep(supervisorLaunchdStopPollInterval)
	}
}

func newSupervisorLogsCmd(stdout, stderr io.Writer) *cobra.Command {
	var numLines int
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Tail the supervisor log file",
		Long: `Tail the machine-wide supervisor log file.

Shows recent log output from background and service-managed supervisor runs.

When GC_SUPERVISOR_LOG_TEE=0 is set in this shell, the supervisor may be
writing only to the service manager's log: an existing log file is still
tailed (with a staleness warning), and when the file is absent the command
points at the service manager's log instead.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doSupervisorLogs(numLines, follow, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().IntVarP(&numLines, "lines", "n", 50, "number of lines to show")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow log output")
	return cmd
}

// supervisorLogsJournalCmd builds the journalctl invocation for the
// gc-managed systemd unit, mirroring the requested -n/-f flags.
func supervisorLogsJournalCmd(numLines int, follow bool) string {
	journalCmd := fmt.Sprintf("journalctl --user -u %s -n %d", supervisorSystemdServiceName(), numLines)
	if follow {
		journalCmd += " -f"
	}
	return journalCmd
}

// supervisorLogsTeeDisabledHint builds the operator-facing pointer printed by
// `gc supervisor logs` when GC_SUPERVISOR_LOG_TEE=0 disables the supervisor
// log tee and no log file exists: there is nothing to tail, so direct the
// operator at the service manager's log instead (journalctl on linux).
func supervisorLogsTeeDisabledHint(goos string, numLines int, follow bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "gc supervisor logs: log tee is disabled (%s=0); supervisor output goes to the service manager log\n", supervisorLogTeeEnv)
	if goos == "linux" {
		fmt.Fprintf(&b, "gc supervisor logs: try: %s\n", supervisorLogsJournalCmd(numLines, follow))
	}
	return b.String()
}

// supervisorLogsTeeDisabledWarning builds the warning printed before tailing
// an existing log file while GC_SUPERVISOR_LOG_TEE=0 is set in the CLI's
// environment. The file may still be live: manual `gc supervisor start`,
// `gc start` restarts, and gc-generated service units all write it via
// fd/unit redirection regardless of the env, and a service unit's
// Environment= is invisible to this process.
func supervisorLogsTeeDisabledWarning(goos, logPath string, numLines int, follow bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "gc supervisor logs: warning: %s=0 is set in this environment; if the supervisor honors it, %s is stale\n", supervisorLogTeeEnv, logPath)
	if goos == "linux" {
		fmt.Fprintf(&b, "gc supervisor logs: service manager log: %s\n", supervisorLogsJournalCmd(numLines, follow))
	}
	return b.String()
}

func doSupervisorLogs(numLines int, follow bool, stdout, stderr io.Writer) int {
	logPath := supervisorLogPath()
	if _, err := os.Stat(logPath); os.IsNotExist(err) {
		if supervisorLogTeeDisabled() {
			// No log file and the tee is disabled in this shell: nothing to
			// tail, so point the operator at the service manager's log.
			fmt.Fprint(stderr, supervisorLogsTeeDisabledHint(goruntime.GOOS, numLines, follow)) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintf(stderr, "gc supervisor logs: log file not found: %s\n", logPath) //nolint:errcheck // best-effort stderr
		return 1
	}
	if supervisorLogTeeDisabled() {
		// The file exists even though this shell disables the tee. Most
		// deployment shapes write it via fd/unit redirection independent of
		// the env, so the file is likely live; warn and tail instead of
		// misdirecting incident debugging away from real logs.
		fmt.Fprint(stderr, supervisorLogsTeeDisabledWarning(goruntime.GOOS, logPath, numLines, follow)) //nolint:errcheck // best-effort stderr
	}

	err := tailfile.Tail(context.Background(), logPath, numLines, follow, stdout, func() {
		fmt.Fprintf(stderr, "gc supervisor logs: %s: file truncated\n", logPath) //nolint:errcheck // best-effort stderr
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor logs: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

func newSupervisorInstallCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the supervisor as a platform service",
		Long: `Install the machine-wide supervisor as a platform service that
starts on login.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doSupervisorInstall(stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&supervisorInstallForce, "force", false,
		"overwrite an existing service unit even if it references a different gc binary")
	return cmd
}

func doSupervisorInstall(stdout, stderr io.Writer) int {
	if err := refuseSupervisorOnWorkerSite(); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	delegation, delegated, err := supervisorSystemdDelegation()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if delegated {
		// The operator-managed unit owns the supervisor lifecycle;
		// installing gc's own service alongside it would leave two
		// service managers fighting over one supervisor.
		fmt.Fprintf(stderr, "gc supervisor install: %s is set (delegated to unit %q); gc does not install its own service files in delegated mode. Unset %s to manage gc's own service.\n", supervisorSystemdUnitEnv, delegation.Unit, supervisorSystemdUnitEnv) //nolint:errcheck // best-effort stderr
		return 1
	}
	if msg, blocked := platformSupervisorHomeOverrideError(); blocked {
		fmt.Fprintf(stderr, "gc supervisor install: %s\n", msg) //nolint:errcheck // best-effort stderr
		return 1
	}
	data, err := buildSupervisorServiceData()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return installSupervisorService(goruntime.GOOS, data, stdout, stderr)
}

func newSupervisorUninstallCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the platform service",
		Long: `Remove the platform service and stop the machine-wide supervisor.

On systemd, uninstall refuses to remove an active unit when the supervisor
control socket is unavailable. Start the supervisor first so it can re-adopt
preserved sessions, then retry uninstall.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doSupervisorUninstall(stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
}

// supervisorUninstallHomeGuard is the HOME-override check doSupervisorUninstall
// applies. It is a var so a test that must reach the uninstall under a
// throwaway HOME can stand it down: service unit paths derive only from $HOME,
// so pinning the real HOME there would let the test remove the operator's real
// unit.
var supervisorUninstallHomeGuard = platformSupervisorHomeOverrideError

func doSupervisorUninstall(stdout, stderr io.Writer) int {
	delegation, delegated, derr := supervisorSystemdDelegation()
	if derr != nil {
		fmt.Fprintf(stderr, "gc supervisor uninstall: %v\n", derr) //nolint:errcheck // best-effort stderr
		return 1
	}
	if delegated {
		// Uninstall is a legitimate migration step (removing gc's legacy
		// unit after delegating), so warn rather than refuse: only
		// gc-owned service files are touched, never the delegated unit.
		fmt.Fprintf(stderr, "gc supervisor uninstall: warning: %s is set (delegated to unit %q); uninstall removes only gc's own service files and does not touch the delegated unit\n", supervisorSystemdUnitEnv, delegation.Unit) //nolint:errcheck // best-effort stderr
	}
	// Under an overridden HOME the unit paths resolve somewhere the service
	// manager never looks, so uninstall would find nothing, report success, and
	// leave the real unit installed. Refuse, as install and start do.
	if msg, blocked := supervisorUninstallHomeGuard(); blocked {
		fmt.Fprintf(stderr, "gc supervisor uninstall: %s\n", msg) //nolint:errcheck // best-effort stderr
		return 1
	}
	data, err := buildSupervisorServiceData()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor uninstall: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	switch goruntime.GOOS {
	case "darwin":
		return uninstallSupervisorLaunchd(data, stdout, stderr)
	case "linux":
		return uninstallSupervisorSystemd(data, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gc supervisor uninstall: %v\n", newSupervisorServiceManagerUnsupportedError("gc supervisor uninstall")) //nolint:errcheck // best-effort stderr
		return 1
	}
}

func supervisorLogPath() string {
	return filepath.Join(supervisor.DefaultHome(), "supervisor.log")
}

func ensureSupervisorServiceLogDir(logPath string) error {
	dir := filepath.Dir(logPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating supervisor log dir %s: %w", dir, err)
	}
	return nil
}

type supervisorServiceData struct {
	GCPath        string
	LogPath       string
	GCHome        string
	XDGRuntimeDir string
	LaunchdLabel  string
	SafeName      string
	Path          string
	ExtraEnv      []supervisorServiceEnvVar
	// PortInUseExitCode is the exit code the supervisor returns on a duplicate
	// API-port collision; the systemd unit lists it in RestartPreventExitStatus
	// so a duplicate install does not crash-loop on the shared port.
	PortInUseExitCode int
}

type supervisorServiceEnvVar struct {
	Name  string
	Value string
}

func buildSupervisorServiceData() (*supervisorServiceData, error) {
	gcExe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("finding executable: %w", err)
	}
	homeDir, _ := os.UserHomeDir()
	gcPath := resolveStableSupervisorBinaryPath(homeDir, stableSupervisorBinaryGopath(homeDir), gcExe)
	home := supervisor.DefaultHome()
	xdgRuntimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if supervisor.UsesIsolatedGCHomeOverride() {
		xdgRuntimeDir = ""
	}
	extraEnv, err := withRecordedTmuxTmpdir(supervisorServiceExtraEnv())
	if err != nil {
		return nil, err
	}
	return &supervisorServiceData{
		GCPath:            gcPath,
		LogPath:           supervisorLogPath(),
		GCHome:            home,
		XDGRuntimeDir:     xdgRuntimeDir,
		LaunchdLabel:      supervisorLaunchdLabel(),
		SafeName:          sanitizeServiceName(filepath.Base(home)),
		Path:              searchpath.ExpandPath(homeDir, goruntime.GOOS, os.Getenv("PATH")),
		ExtraEnv:          extraEnv,
		PortInUseExitCode: supervisorExitCodePortInUse,
	}, nil
}

const (
	supervisorBinaryName       = "gc"
	supervisorUserLocalBinPath = ".local/bin"
	supervisorGopathBinPath    = "bin"
)

// resolveStableSupervisorBinaryPath picks a stable install path for the
// supervisor service unit's ExecStart when one points at the same binary as
// currentExe; otherwise it returns currentExe. This prevents `gc supervisor
// install` from pinning the unit to a transient path (e.g. /tmp/gc) that
// later install paths (`make install`, gcsync) never refresh, or to a
// versioned path that the next upgrade replaces. On Linux os.Executable
// resolves symlinks, so a Homebrew gc reports its keg,
// <prefix>/Cellar/<formula>/<version>/bin/gc, rather than the link it was run
// through, and a unit recording the keg kept the supervisor on the old
// version after every `brew upgrade`. stableSupervisorBinaryCandidates lists
// the candidates in order; the search path is this process's PATH.
func resolveStableSupervisorBinaryPath(homeDir, gopath, currentExe string) string {
	if currentExe == "" {
		return currentExe
	}
	runningInfo, err := os.Stat(currentExe)
	if err != nil {
		return currentExe
	}
	for _, candidate := range stableSupervisorBinaryCandidates(homeDir, gopath, currentExe, os.Getenv("PATH")) {
		if supervisorBinaryCandidateMatches(candidate, runningInfo) {
			return candidate
		}
	}
	return currentExe
}

// stableSupervisorBinaryCandidates lists, in order of preference, the paths a
// service unit may record in place of currentExe: ~/.local/bin/gc and
// $GOPATH/bin/gc; then, when currentExe runs from a Homebrew keg, the
// formula's opt link and the prefix's bin link
// (homebrewStableBinaryCandidates); then gc in each absolute directory of
// searchPath, in order. The search path adds none when currentExe is itself
// gc in one of its directories: a binary that runs from a PATH directory is
// what a shell runs by name, so it is recorded as is rather than as a link
// to it, which may live in a directory that does not outlive the session (a
// temporary shim directory). resolveStableSupervisorBinaryPath takes the
// first candidate that resolves to the running binary.
func stableSupervisorBinaryCandidates(homeDir, gopath, currentExe, searchPath string) []string {
	var out []string
	if homeDir != "" {
		out = append(out, filepath.Join(homeDir, supervisorUserLocalBinPath, supervisorBinaryName))
	}
	if gopath != "" {
		out = append(out, filepath.Join(gopath, supervisorGopathBinPath, supervisorBinaryName))
	}
	out = append(out, homebrewStableBinaryCandidates(currentExe)...)
	self := filepath.Clean(currentExe)
	var onPath []string
	for _, dir := range filepath.SplitList(searchPath) {
		// A relative entry (including the empty one, the current
		// directory) names no fixed file a unit could record.
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, supervisorBinaryName)
		if candidate == self {
			return out
		}
		onPath = append(onPath, candidate)
	}
	return append(out, onPath...)
}

// homebrewStableBinaryCandidates returns the stable links to a binary that
// runs from a Homebrew keg, <prefix>/Cellar/<formula>/<version>/bin/<name>:
// <prefix>/opt/<formula>/bin/<name>, which Homebrew points at the formula's
// new keg on every upgrade and keeps while the formula is unlinked, then
// <prefix>/bin/<name>, the link a shell with Homebrew's bin on its PATH runs.
// The prefix is taken from the keg path itself, so every Homebrew prefix
// works without asking brew. It returns nil for any other path.
func homebrewStableBinaryCandidates(exe string) []string {
	if !filepath.IsAbs(exe) {
		return nil
	}
	exe = filepath.Clean(exe)
	binDir := filepath.Dir(exe)
	formulaDir := filepath.Dir(filepath.Dir(binDir))
	cellarDir := filepath.Dir(formulaDir)
	if filepath.Base(binDir) != "bin" || filepath.Base(cellarDir) != "Cellar" {
		return nil
	}
	prefix := filepath.Dir(cellarDir)
	name := filepath.Base(exe)
	return []string{
		filepath.Join(prefix, "opt", filepath.Base(formulaDir), "bin", name),
		filepath.Join(prefix, "bin", name),
	}
}

func supervisorBinaryCandidateMatches(candidate string, runningInfo os.FileInfo) bool {
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return false
	}
	if info.Mode()&0o111 == 0 {
		return false
	}
	return os.SameFile(info, runningInfo)
}

func stableSupervisorBinaryGopath(homeDir string) string {
	if v := strings.TrimSpace(os.Getenv("GOPATH")); v != "" {
		return v
	}
	if homeDir == "" {
		return ""
	}
	return filepath.Join(homeDir, "go")
}

func sanitizeServiceName(name string) string {
	return supervisor.SanitizeServiceName(name)
}

var supervisorServiceEnvNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Keep persistent service-file env narrow. Provider credentials and user
// context need to survive launchd/systemd startup; arbitrary shell state can
// be opted in with GC_SUPERVISOR_ENV. That same opt-in list is also read by
// passthroughEnv (cmd_start.go) to decide which non-GC_-prefixed vars reach
// every spawned agent session — one list, not two that have to be kept in
// sync by hand.
//
// GC_BD_VERSION_GUARD (bdVersionGuardEnv) is here because the supervisor's
// bd range check (supervisorCheckBDRange) reads the override from its own
// environment: `GC_BD_VERSION_GUARD=warn gc start` must reach the service
// file, and units written by gc 1.5.2 carry it already. GC_SHARED_STORE_GUARD
// (sharedStoreGuardEnv) is here for the same reason: the supervisor's shared
// bead store check (checkSharedBeadStores) reads its override there.
var supervisorServiceEnvKeys = map[string]bool{
	// beads' pooled per-I/O deadline overrides (#1861 rationale, like the
	// GC_DOLT_* keys). The supervisor's in-process store opens honor ONLY the
	// env rung — the config.yaml rung reads a viper only cmd/bd initializes,
	// .beads/.env is bd-main-only — so on a shared/hub-bound Dolt store where
	// the 10s default is too tight these must survive plist regeneration.
	// Scope: two opens withhold the BEADS_ namespace by design and keep the
	// defaults either way — the storebinding workspace open, and the opt-in
	// proxied-native read lane (GC_BEADS_PROXIED_NATIVE), whose own knob
	// GC_BEADS_PROXIED_READ_BUDGET is a wall-clock cap on a whole read's
	// retry chain, not a per-I/O deadline. Keep these keys out of
	// nativeDoltOpenEnvKeys: that projection unsets a listed key whenever
	// the open's env map omits it, as it omits these.
	"BEADS_DOLT_POOL_READ_TIMEOUT":             true,
	"BEADS_DOLT_POOL_WRITE_TIMEOUT":            true,
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true,
	"CLAUDE_CODE_EFFORT_LEVEL":                 true,
	"CLAUDE_CODE_OAUTH_TOKEN":                  true,
	"CLAUDE_CODE_SUBAGENT_MODEL":               true,
	"CLAUDE_CONFIG_DIR":                        true,
	bdVersionGuardEnv:                          true,
	sharedStoreGuardEnv:                        true,
	beads.RemoteListOneReadEnv:                 true, // the controller's http one-request list kill switch (#10321)
	"GC_DOLT_LOGLEVEL":                         true,
	"GC_DOLT_PASSWORD":                         true,
	"GC_DOLT_USER":                             true,
	"T3_HOME":                                  true,
	"T3_WS_URL":                                true,
	"T3CODE_HOME":                              true,
	"HOME":                                     true,
	"LANG":                                     true,
	"LC_ALL":                                   true,
	"LC_CTYPE":                                 true,
	"LOGNAME":                                  true,
	"SHELL":                                    true,
	"TMUX_TMPDIR":                              true,
	"USER":                                     true,
	"XDG_CONFIG_HOME":                          true,
	"XDG_STATE_HOME":                           true,

	// The non-secret inputs to the beads library's http credential ladder,
	// plain-http consent and the proxy settings its client reads from env, so
	// the controller's in-process `bd connect` (Beads Cloud) opens, and the
	// bd, sessions and gates it spawns, authenticate under systemd/launchd
	// (see bd_env_library_backend_credentials.go). Each is written only when
	// set, and only when the unit is regenerated (`gc start` with a service
	// manager, or `gc supervisor install`). BEADS_CREDENTIALS_FILE is made
	// absolute (normalizeSupervisorServiceCredentialPaths).
	// BEADS_HTTP_CA_FILE is written as set: bd refuses a relative CA path, and
	// the in-process data plane trusts only the CA `bd connect --ca-file`
	// recorded, so the variable serves gc-spawned bd and the token request.
	// The proxy keys apply to all of the supervisor's outbound HTTP. The unit
	// file is written 0600 (supervisorServiceFileMode), which matters because
	// a proxy URL can carry credentials. The raw BEADS_HTTP_TOKEN is
	// deliberately absent: a secret at rest in the unit is the explicit
	// GC_SUPERVISOR_ENV opt-in.
	beadsCredentialsFileEnv:   true,
	beadsHTTPAllowInsecureEnv: true,
	beadsHTTPCAFileEnv:        true,
	beadsHTTPTokenCommandEnv:  true,
	"HTTP_PROXY":              true,
	"HTTPS_PROXY":             true,
	"NO_PROXY":                true,
	"http_proxy":              true,
	"https_proxy":             true,
	"no_proxy":                true,
}

var supervisorServiceFixedEnvKeys = map[string]bool{
	"GC_HOME":                             true,
	execenv.UsageMetricsDisableEnv:        true,
	supervisorPreserveSessionsOnSignalEnv: true,
	"PATH":                                true,
	"XDG_RUNTIME_DIR":                     true,
}

func supervisorServiceExtraEnv() []supervisorServiceEnvVar {
	env := make(map[string]string)
	explicitEnvKeys := supervisorServiceExplicitEnvKeys(os.Getenv("GC_SUPERVISOR_ENV"))
	explicitEnvKeySet := make(map[string]bool, len(explicitEnvKeys))
	for _, key := range explicitEnvKeys {
		explicitEnvKeySet[key] = true
	}
	for _, entry := range os.Environ() {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || val == "" || !shouldPersistSupervisorEnv(key) {
			continue
		}
		env[key] = val
	}
	for _, key := range explicitEnvKeys {
		if val := os.Getenv(key); val != "" {
			env[key] = val
		}
	}
	// Merge a persistent machine-local secrets file (${GC_HOME}/secrets.env)
	// as a fallback tier. `gc start` snapshots the calling shell's env into
	// the service file, so a credential that lives only in this file and was
	// never exported into the invoking shell would otherwise be dropped —
	// yielding a blank value and a silent provider auth failure. A non-empty
	// value already in env (from the shell scan or a GC_SUPERVISOR_ENV opt-in)
	// still takes precedence; the file only fills keys those tiers left unset.
	// As elsewhere in this function, an empty value counts as unset. A file
	// entry must clear the same gate the other tiers use — the persist
	// allowlist or an explicit opt-in — so a stray key cannot bloat the
	// service env.
	for key, val := range supervisorSecretsEnvFileEntries() {
		if val == "" {
			continue
		}
		if _, ok := env[key]; ok {
			continue
		}
		if !shouldPersistSupervisorEnv(key) && !explicitEnvKeySet[key] {
			continue
		}
		env[key] = val
	}
	// Fall back to `launchctl getenv` for known-allowlisted keys and
	// for GC_SUPERVISOR_ENV opt-ins. Without this, launchctl-set
	// documented Dolt credential/logging settings are silently dropped:
	// the plist's EnvironmentVariables block scopes the spawned
	// supervisor's env, and `os.Environ()` only sees what's exported in
	// the calling shell.
	launchctlKeys := make([]string, 0, len(supervisorServiceEnvKeys)+len(explicitEnvKeys))
	launchctlSeen := make(map[string]bool, cap(launchctlKeys))
	for key := range supervisorServiceEnvKeys {
		launchctlSeen[key] = true
		launchctlKeys = append(launchctlKeys, key)
	}
	for _, key := range explicitEnvKeys {
		if launchctlSeen[key] {
			continue
		}
		launchctlSeen[key] = true
		launchctlKeys = append(launchctlKeys, key)
	}
	sort.Strings(launchctlKeys)
	for _, key := range launchctlKeys {
		if _, ok := env[key]; ok {
			continue
		}
		if val := supervisorLaunchctlGetenv(key); val != "" {
			env[key] = val
		}
	}
	normalizeSupervisorServiceCredentialPaths(env)
	// This process is a Gas City-owned recursive child. Assign the canonical
	// fixed value after every inherited, explicit, secrets-file, and launchctl
	// tier so none can re-enable product metrics in the service process.
	env[execenv.UsageMetricsDisableEnv] = execenv.UsageMetricsDisableValue

	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]supervisorServiceEnvVar, 0, len(keys))
	for _, key := range keys {
		out = append(out, supervisorServiceEnvVar{Name: key, Value: env[key]})
	}
	return out
}

// normalizeSupervisorServiceCredentialPaths makes the beads credentials file
// absolute against the directory `gc start` ran in: the supervisor runs
// elsewhere, and bd's client_credentials token cache, kept beside the
// credentials file, is disabled for a relative path. A key no tier set stays
// unset; the supervisor resolves bd's default credentials file from the HOME
// the unit already carries.
func normalizeSupervisorServiceCredentialPaths(env map[string]string) {
	if value, ok := env[beadsCredentialsFileEnv]; ok {
		env[beadsCredentialsFileEnv] = doltauth.ResolveCredentialsFile(value)
	}
}

func shouldPersistSupervisorEnv(key string) bool {
	if !supervisorServiceEnvNameRE.MatchString(key) || supervisorServiceFixedEnvKeys[key] {
		return false
	}
	if supervisorServiceEnvKeys[key] {
		return true
	}
	if isProviderCredentialEnv(key) {
		return os.Getenv(supervisorOmitProviderCredsEnv) != "1"
	}
	return false
}

func isProviderCredentialEnv(key string) bool {
	return processenv.IsProviderCredentialEnv(key)
}

// supervisorSecretsEnvFileName is the dotenv-style file under GC_HOME that
// supervisorServiceExtraEnv merges as a persistent, machine-local source of
// provider credentials and other allowlisted service env.
const supervisorSecretsEnvFileName = "secrets.env"

// supervisorSecretsEnvFilePath returns the absolute path to the supervisor
// secrets file (${GC_HOME}/secrets.env).
func supervisorSecretsEnvFilePath() string {
	return filepath.Join(supervisor.DefaultHome(), supervisorSecretsEnvFileName)
}

// supervisorSecretsEnvFileEntries reads ${GC_HOME}/secrets.env and returns its
// parsed key/value pairs. A missing file is the normal case and yields nil. A
// present-but-unreadable file is logged to stderr and ignored so a bad
// secrets file never blocks supervisor install/start. A malformed line is
// logged to stderr individually and skipped; every other, validly-parsed
// entry in the file is still returned. The caller still gates whatever is
// returned on the persist allowlist or an explicit GC_SUPERVISOR_ENV opt-in.
func supervisorSecretsEnvFileEntries() map[string]string {
	path := supervisorSecretsEnvFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "gc: reading supervisor secrets file %q: %v\n", path, err)
		}
		return nil
	}
	entries, errs := processenv.ParseEnvFile(string(data))
	for _, parseErr := range errs {
		fmt.Fprintf(os.Stderr, "gc: parsing supervisor secrets file %q: %v\n", path, parseErr)
	}
	return entries
}

func supervisorServiceExplicitEnvKeys(raw string) []string {
	fields := strings.Fields(strings.NewReplacer(",", " ", ";", " ").Replace(raw))
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, field := range fields {
		key := strings.TrimSpace(field)
		if key == "" || seen[key] || !supervisorServiceEnvNameRE.MatchString(key) || supervisorServiceFixedEnvKeys[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

const (
	defaultSupervisorLaunchdLabel = "com.gascity.supervisor"
	defaultSupervisorSystemdUnit  = "gascity-supervisor.service"
)

func supervisorServiceSuffix() string {
	if !supervisor.UsesIsolatedGCHomeOverride() {
		return ""
	}
	return supervisor.ServiceSuffix(isolatedSupervisorHome())
}

func supervisorLaunchdLabel() string {
	if suffix := supervisorServiceSuffix(); suffix != "" {
		return defaultSupervisorLaunchdLabel + "." + suffix
	}
	return defaultSupervisorLaunchdLabel
}

func supervisorSystemdServiceName() string {
	if suffix := supervisorServiceSuffix(); suffix != "" {
		return supervisorSystemdUnitPrefix + suffix + ".service"
	}
	return defaultSupervisorSystemdUnit
}

// supervisorLaunchdTemplate has no equivalent of systemd's
// RestartPreventExitStatus: launchd's KeepAlive dict below has no
// per-exit-code / LastExitStatus key, so a duplicate supervisor that exits
// with supervisorExitCodePortInUse (see cmd_supervisor.go) is still
// "Crashed" (any nonzero exit) and gets restarted regardless of exit code.
// The port-in-use message is worded accordingly on darwin (see
// supervisorPortInUseMessage) instead of falsely claiming "without restart".
// Real macOS duplicate-instance suppression is a different mechanism and is
// tracked separately: gc-s53wv.
const supervisorLaunchdTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>{{xmlesc .LaunchdLabel}}</string>
    <key>ProgramArguments</key>
    <array>
        <string>{{xmlesc .GCPath}}</string>
        <string>supervisor</string>
        <string>run</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <dict>
        <key>Crashed</key>
        <true/>
        <key>SuccessfulExit</key>
        <false/>
    </dict>
    <key>StandardOutPath</key>
    <string>{{xmlesc .LogPath}}</string>
    <key>StandardErrorPath</key>
    <string>{{xmlesc .LogPath}}</string>
    <key>EnvironmentVariables</key>
    <dict>
        <key>GC_HOME</key>
        <string>{{xmlesc .GCHome}}</string>
        {{if .XDGRuntimeDir}}
        <key>XDG_RUNTIME_DIR</key>
        <string>{{xmlesc .XDGRuntimeDir}}</string>
        {{end}}
        <key>PATH</key>
        <string>{{xmlesc .Path}}</string>
        <key>GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL</key>
        <string>1</string>
        {{range .ExtraEnv}}
        <key>{{xmlesc .Name}}</key>
        <string>{{xmlesc .Value}}</string>
        {{end}}
    </dict>
</dict>
</plist>
`

const supervisorSystemdTemplate = `[Unit]
Description=Gas City machine supervisor

[Service]
Type=simple
# Signal only the main supervisor PID on stop. The systemd default
# (control-group) would cascade SIGTERM to tmux servers spawned by
# 'gc supervisor run' that live in this cgroup, killing one-per-bead
# session conversation history. The reconciler re-adopts tmux on start.
KillMode=process
ExecStart={{systemdpath .GCPath}} supervisor run
Restart=always
RestartSec=5s
# A duplicate supervisor that loses the shared API port exits with this code.
# Restarting it would just crash-loop forever (see ga-ceq), so don't.
RestartPreventExitStatus={{.PortInUseExitCode}}
StandardOutput=append:{{systemdspec .LogPath}}
StandardError=append:{{systemdspec .LogPath}}
Environment=GC_HOME="{{systemdspec .GCHome}}"
{{if .XDGRuntimeDir}}Environment=XDG_RUNTIME_DIR="{{systemdspec .XDGRuntimeDir}}"
{{end}}Environment=PATH="{{systemdspec .Path}}"
Environment=GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL="1"
{{range .ExtraEnv}}Environment={{systemdenv .Name .Value}}
{{end}}

[Install]
WantedBy=default.target
`

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func systemdEnv(name, value string) string {
	return name + "=" + strconv.Quote(systemdEscapeSpecifiers(value))
}

// systemdEscapeSpecifiers doubles every % so systemd reads it literally.
// systemd resolves % specifiers in Environment=, ExecStart= and
// StandardOutput=, and drops a line whose specifier does not resolve, so an
// unescaped percent-encoded proxy password (p%40ss) or a path with a % in it
// would vanish from the unit. Every value gc writes into the unit goes
// through this; the launchd plist needs only XML escaping.
func systemdEscapeSpecifiers(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

// supervisorSystemdQuotePath quotes a path for use in a systemd ExecStart line.
// Paths that contain no spaces, double-quotes, or backslashes are returned as-is;
// all others are wrapped in strconv.Quote to produce Go-style double-quoted strings,
// which systemd unit parsers understand as the quoted-exec-path format.
func supervisorSystemdQuotePath(s string) string {
	s = systemdEscapeSpecifiers(s)
	if strings.ContainsAny(s, " \"\\") {
		return strconv.Quote(s)
	}
	return s
}

func renderSupervisorTemplate(tmplStr string, data *supervisorServiceData) (string, error) {
	funcMap := template.FuncMap{"xmlesc": xmlEscape, "systemdenv": systemdEnv, "systemdpath": supervisorSystemdQuotePath, "systemdspec": systemdEscapeSpecifiers}
	tmpl, err := template.New("service").Funcs(funcMap).Parse(tmplStr)
	if err != nil {
		return "", err
	}
	var buf strings.Builder
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func writeSupervisorServiceFile(path string, content []byte) error {
	if _, err := os.Stat(path); err == nil {
		if err := os.Chmod(path, supervisorServiceFileMode); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.WriteFile(path, content, supervisorServiceFileMode); err != nil {
		return err
	}
	return os.Chmod(path, supervisorServiceFileMode)
}

// supervisorLaunchdPlistPath is a var so tests can point the launchd
// probes at a temporary plist without overriding HOME, which
// platformSupervisorHomeOverrideError rejects.
var supervisorLaunchdPlistPath = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
}

// supervisorLaunchdDomain is the launchd domain the agent runs in, the
// logged-in user's GUI session. Commands that act on the job and probes that
// read its overrides both address it, so they cannot drift apart.
func supervisorLaunchdDomain() string {
	return "gui/" + strconv.Itoa(os.Getuid())
}

func supervisorLaunchdServiceTarget(label string) string {
	if label == "" {
		label = supervisorLaunchdLabel()
	}
	return supervisorLaunchdDomain() + "/" + label
}

func loadAndStartSupervisorLaunchd(path, label string) error {
	target := supervisorLaunchdServiceTarget(label)
	if err := supervisorLaunchctlRun("enable", target); err != nil {
		return fmt.Errorf("enable %s: %w", target, err)
	}
	if err := supervisorLaunchctlRun("load", path); err != nil {
		return fmt.Errorf("load %s: %w", path, err)
	}
	if err := supervisorLaunchctlRun("kickstart", "-p", target); err != nil {
		return fmt.Errorf("kickstart -p %s: %w", target, err)
	}
	return nil
}

func loadAndStartSupervisorLaunchdForRollback(path, label string, stderr io.Writer) error {
	target := supervisorLaunchdServiceTarget(label)
	if err := supervisorLaunchctlRun("enable", target); err != nil {
		warnSupervisorLaunchdRollback(stderr, "enable %s: %v", target, err)
	}
	if err := supervisorLaunchctlRun("load", path); err != nil {
		return fmt.Errorf("load %s: %w", path, err)
	}
	if err := supervisorLaunchctlRun("kickstart", "-p", target); err != nil {
		warnSupervisorLaunchdRollback(stderr, "kickstart -p %s: %v", target, err)
	}
	return nil
}

func warnSupervisorLaunchdRollback(stderr io.Writer, format string, args ...any) {
	if stderr == nil {
		return
	}
	fmt.Fprintf(stderr, "gc supervisor install: warning: restoring launchd service: "+format+"\n", args...) //nolint:errcheck // best-effort stderr
}

func legacySupervisorLaunchdPlistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", defaultSupervisorLaunchdLabel+".plist")
}

func supervisorSystemdServicePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "systemd", "user", supervisorSystemdServiceName())
}

func legacySupervisorSystemdServicePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "systemd", "user", defaultSupervisorSystemdUnit)
}

func isolatedSupervisorHome() string {
	return normalizePathForCompare(strings.TrimSpace(os.Getenv("GC_HOME")))
}

func legacySupervisorTargetsCurrentHome(path string) bool {
	if !supervisor.UsesIsolatedGCHomeOverride() {
		return false
	}
	gcHome := isolatedSupervisorHome()
	if gcHome == "" {
		return false
	}
	legacyHome, ok := legacySupervisorHome(path)
	return ok && samePath(legacyHome, gcHome)
}

func legacySupervisorHome(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	switch filepath.Ext(path) {
	case ".plist":
		return launchdSupervisorHome(data)
	case ".service":
		return systemdSupervisorHome(data)
	default:
		return "", false
	}
}

type plistValue struct {
	text string
	dict map[string]plistValue
}

func launchdSupervisorHome(data []byte) (string, bool) {
	gcHome, ok := launchdPlistEnvValue(data, "GC_HOME")
	if !ok || gcHome == "" {
		return "", false
	}
	return filepath.Clean(gcHome), true
}

// launchdPlistEnvValue is the value the plist data holds sets key to in its
// EnvironmentVariables, and whether it sets key there.
func launchdPlistEnvValue(data []byte, key string) (string, bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", false
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "dict" {
			continue
		}
		root, err := parsePlistDict(dec)
		if err != nil {
			return "", false
		}
		value, ok := root["EnvironmentVariables"].dict[key]
		return value.text, ok
	}
}

func parsePlistDict(dec *xml.Decoder) (map[string]plistValue, error) {
	dict := make(map[string]plistValue)
	currentKey := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			switch tok.Name.Local {
			case "key":
				var key string
				if err := dec.DecodeElement(&key, &tok); err != nil {
					return nil, err
				}
				currentKey = key
			case "string":
				var value string
				if err := dec.DecodeElement(&value, &tok); err != nil {
					return nil, err
				}
				if currentKey != "" {
					dict[currentKey] = plistValue{text: value}
					currentKey = ""
				}
			case "dict":
				nested, err := parsePlistDict(dec)
				if err != nil {
					return nil, err
				}
				if currentKey != "" {
					dict[currentKey] = plistValue{dict: nested}
					currentKey = ""
				}
			default:
				if err := skipXMLElement(dec); err != nil {
					return nil, err
				}
				if currentKey != "" {
					dict[currentKey] = plistValue{}
					currentKey = ""
				}
			}
		case xml.EndElement:
			if tok.Name.Local == "dict" {
				return dict, nil
			}
		}
	}
}

func skipXMLElement(dec *xml.Decoder) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

func systemdSupervisorHome(data []byte) (string, bool) {
	gcHome, ok := systemdUnitEnvValue(data, "GC_HOME")
	if !ok {
		return "", false
	}
	return filepath.Clean(gcHome), true
}

// systemdUnitEnvValue is the value the first Environment= line of the unit
// data holds sets key to, unquoted as gc writes it (systemdEnv), and whether
// a line sets key.
func systemdUnitEnvValue(data []byte, key string) (string, bool) {
	prefix := "Environment=" + key + "="
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		value, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), prefix)
		if !ok {
			continue
		}
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted, true
		}
		return value, true
	}
	return "", false
}

func unloadLegacySupervisorLaunchd(remove bool) error {
	path := legacySupervisorLaunchdPlistPath()
	if samePath(path, supervisorLaunchdPlistPath()) || !legacySupervisorTargetsCurrentHome(path) {
		return nil
	}
	_ = supervisorLaunchctlRun("unload", path)
	if remove {
		_ = supervisorLaunchctlRun("disable", supervisorLaunchdServiceTarget(defaultSupervisorLaunchdLabel))
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing legacy plist %s: %w", path, err)
		}
	}
	return nil
}

func unloadLegacySupervisorSystemd(remove bool) error {
	path := legacySupervisorSystemdServicePath()
	if samePath(path, supervisorSystemdServicePath()) || !legacySupervisorTargetsCurrentHome(path) {
		return nil
	}
	_ = supervisorSystemctlRun("--user", "stop", defaultSupervisorSystemdUnit)
	if remove {
		_ = supervisorSystemctlRun("--user", "disable", defaultSupervisorSystemdUnit)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing legacy unit %s: %w", path, err)
		}
	}
	return nil
}

func rollbackNewSupervisorLaunchdInstall(path string, restoreLegacy bool, stderr io.Writer) error {
	var errs []error
	_ = supervisorLaunchctlRun("unload", path)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Errorf("removing failed plist %s during rollback: %w", path, err))
	}
	if restoreLegacy {
		if err := loadAndStartSupervisorLaunchdForRollback(legacySupervisorLaunchdPlistPath(), defaultSupervisorLaunchdLabel, stderr); err != nil {
			errs = append(errs, fmt.Errorf("restoring legacy plist %s: %w", legacySupervisorLaunchdPlistPath(), err))
		}
	}
	return errors.Join(errs...)
}

func restorePreviousSupervisorLaunchdInstall(path string, previousContent []byte, stderr io.Writer) error {
	var errs []error
	_ = supervisorLaunchctlRun("unload", path)
	if err := writeSupervisorServiceFile(path, previousContent); err != nil {
		errs = append(errs, fmt.Errorf("restoring previous plist %s: %w", path, err))
	} else if err := loadAndStartSupervisorLaunchdForRollback(path, supervisorLaunchdLabel(), stderr); err != nil {
		errs = append(errs, fmt.Errorf("reloading previous plist %s: %w", path, err))
	}
	return errors.Join(errs...)
}

func rollbackNewSupervisorSystemdInstall(path, service string, restoreLegacy bool) error {
	var errs []error
	_ = supervisorSystemctlRun("--user", "stop", service)
	_ = supervisorSystemctlRun("--user", "disable", service)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		errs = append(errs, fmt.Errorf("removing failed unit %s during rollback: %w", path, err))
	}
	if err := supervisorSystemctlRun("--user", "daemon-reload"); err != nil {
		errs = append(errs, fmt.Errorf("systemctl --user daemon-reload during rollback: %w", err))
	}
	if restoreLegacy {
		if err := supervisorSystemctlRun("--user", "start", defaultSupervisorSystemdUnit); err != nil {
			errs = append(errs, fmt.Errorf("restoring legacy unit %s: %w", defaultSupervisorSystemdUnit, err))
		}
	}
	return errors.Join(errs...)
}

func restorePreviousSupervisorSystemdInstall(path, service string, previousContent []byte, restart bool) error {
	var errs []error
	if restart {
		_ = supervisorSystemctlRun("--user", "stop", service)
	}
	if err := writeSupervisorServiceFile(path, previousContent); err != nil {
		errs = append(errs, fmt.Errorf("restoring previous unit %s: %w", path, err))
		return errors.Join(errs...)
	}
	if err := supervisorSystemctlRun("--user", "daemon-reload"); err != nil {
		errs = append(errs, fmt.Errorf("systemctl --user daemon-reload during rollback: %w", err))
	}
	if restart {
		if err := supervisorSystemctlRun("--user", "enable", service); err != nil {
			errs = append(errs, fmt.Errorf("restoring previous unit enable %s: %w", service, err))
		}
		if err := supervisorSystemctlRun("--user", "start", service); err != nil {
			errs = append(errs, fmt.Errorf("restoring previous unit start %s: %w", service, err))
		}
	}
	return errors.Join(errs...)
}

func warnSupervisorSystemdWarmRefreshPreservedUnit(stderr io.Writer, service string) {
	fmt.Fprintf(stderr, "gc supervisor install: leaving refreshed systemd unit %s in place after warm-refresh failure; not restoring the previous unit because it may lack KillMode=process. Resolve the error, then run 'systemctl --user start %s' or rerun 'gc supervisor install'.\n", service, service) //nolint:errcheck // best-effort stderr
}

func installSupervisorLaunchd(data *supervisorServiceData, stdout, stderr io.Writer) int {
	sweepStaleIsolatedSupervisorServices(stderr)
	content, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: rendering plist: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	path := supervisorLaunchdPlistPath()
	legacyPresent := legacySupervisorTargetsCurrentHome(legacySupervisorLaunchdPlistPath())
	existing, err := os.ReadFile(path)
	hadCurrent := err == nil
	contentUnchanged := hadCurrent && string(existing) == content
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "gc supervisor install: reading existing plist: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if hadCurrent && !supervisorInstallForce &&
		!checkSupervisorInstallBinaryGuard("plist", path, supervisorLaunchdPlistGCPath(string(existing)), data.GCPath, stdout, stderr) {
		return 1
	}
	if contentUnchanged && supervisorAliveHook() != 0 {
		fmt.Fprintf(stdout, "Installed launchd service: %s\n", path) //nolint:errcheck // best-effort stdout
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := ensureSupervisorServiceLogDir(data.LogPath); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := writeSupervisorServiceFile(path, []byte(content)); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: writing plist: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := unloadLegacySupervisorLaunchd(false); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	_ = supervisorLaunchctlRun("unload", path)
	if err := loadAndStartSupervisorLaunchd(path, data.LaunchdLabel); err != nil {
		var rollbackErr error
		if hadCurrent {
			rollbackErr = restorePreviousSupervisorLaunchdInstall(path, existing, stderr)
		} else {
			rollbackErr = rollbackNewSupervisorLaunchdInstall(path, legacyPresent, stderr)
		}
		if rollbackErr != nil {
			fmt.Fprintf(stderr, "gc supervisor install: rollback after launchctl failure: %v\n", rollbackErr) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintf(stderr, "gc supervisor install: launchctl %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := unloadLegacySupervisorLaunchd(true); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: warning: %v\n", err) //nolint:errcheck // best-effort stderr
	}

	fmt.Fprintf(stdout, "Installed launchd service: %s\n", path) //nolint:errcheck // best-effort stdout
	return 0
}

func uninstallSupervisorLaunchd(_ *supervisorServiceData, stdout, stderr io.Writer) int {
	sweepStaleIsolatedSupervisorServices(stderr)
	path := supervisorLaunchdPlistPath()
	active := supervisorLaunchdActive(supervisorLaunchdLabel())
	if sockPath, _ := runningSupervisorSocket(); sockPath != "" {
		// Socket-protocol stop, never the delegated redirect: uninstall is
		// cleaning up gc's OWN service and must not stop an operator's
		// delegated unit (or require systemctl on darwin) as a side effect.
		if code := stopSupervisorViaSocket(stdout, stderr, true, 30*time.Second); code != 0 {
			return code
		}
	} else if active {
		fmt.Fprintf(stderr, "gc supervisor uninstall: launchd service %s is active but the control socket is unavailable; run 'gc supervisor start' to re-adopt sessions, then retry uninstall\n", supervisorLaunchdLabel()) //nolint:errcheck // best-effort stderr
		return 1
	}
	_ = supervisorLaunchctlRun("unload", path)
	_ = supervisorLaunchctlRun("disable", supervisorLaunchdServiceTarget(supervisorLaunchdLabel()))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "gc supervisor uninstall: removing plist: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := unloadLegacySupervisorLaunchd(true); err != nil {
		fmt.Fprintf(stderr, "gc supervisor uninstall: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintf(stdout, "Uninstalled launchd service: %s\n", path) //nolint:errcheck // best-effort stdout
	return 0
}

func waitSupervisorSystemdInactive(service string, timeout time.Duration) bool {
	if !supervisorSystemctlActive(service) {
		return true
	}
	if timeout <= 0 {
		return false
	}
	poll := supervisorSystemdWarmRefreshPollInterval
	if poll <= 0 {
		poll = time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(poll)
		if !supervisorSystemctlActive(service) {
			return true
		}
	}
	return !supervisorSystemctlActive(service)
}

func runningSupervisorPreserveSignalReady() (int, bool, error) {
	_, pid := runningSupervisorSocket()
	if pid <= 0 {
		return 0, false, errors.New("active supervisor control socket is unavailable")
	}
	env, err := supervisorProcReadFile(filepath.Join(supervisorProcRoot, strconv.Itoa(pid), "environ"))
	if err != nil {
		return pid, false, fmt.Errorf("reading active supervisor pid %d environment: %w", pid, err)
	}
	return pid, supervisorProcessEnvMap(env)[supervisorPreserveSessionsOnSignalEnv] == "1", nil
}

func stopSupervisorSystemdForWarmRefresh(service string) ([]string, error) {
	termArgs := []string{"--user", "kill", "--kill-who=main", "--signal=SIGTERM", service}
	if err := supervisorSystemctlRun(termArgs...); err != nil {
		return termArgs, err
	}
	if waitSupervisorSystemdInactive(service, supervisorSystemdWarmRefreshStopTimeout) {
		return termArgs, nil
	}
	killArgs := []string{"--user", "kill", "--kill-who=main", "--signal=SIGKILL", service}
	if err := supervisorSystemctlRun(killArgs...); err != nil {
		return killArgs, err
	}
	return killArgs, nil
}

func installSupervisorSystemd(data *supervisorServiceData, stdout, stderr io.Writer) int {
	sweepStaleIsolatedSupervisorServices(stderr)
	// Check the binary guard before probing systemd so a refused install
	// emits no systemctl calls for the install itself (the stale-service
	// sweep above may still have issued best-effort systemctl calls).
	path := supervisorSystemdServicePath()
	existing, err := os.ReadFile(path)
	hadCurrent := err == nil
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "gc supervisor install: reading existing unit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if hadCurrent && !supervisorInstallForce &&
		!checkSupervisorInstallBinaryGuard("unit", path, supervisorSystemdExecStartBinary(string(existing)), data.GCPath, stdout, stderr) {
		return 1
	}

	// Bail out before we touch the unit file when there is no per-user
	// systemd manager to load it. Otherwise daemon-reload + enable both
	// fail and the rollback path tries daemon-reload again, producing
	// 2-3 cascading "systemctl --user" errors that obscure the real
	// problem. Callers (notably ensureSupervisorRunning) already fall
	// back to a detached supervisor when install returns non-zero, so a
	// single clean error is the right shape here.
	if !supervisorSystemctlUserAvailable() {
		fmt.Fprintf(stderr, //nolint:errcheck // best-effort stderr
			"gc supervisor install: per-user systemd instance is not available "+
				"(systemctl --user could not reach the user manager). "+
				"Either enable lingering for this account ('sudo loginctl enable-linger %s'), "+
				"log in via a PAM session that starts user-systemd, or run the supervisor "+
				"detached (e.g. 'gc supervisor start' without service install).\n",
			currentUsernameForSystemdHint())
		return 1
	}

	content, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: rendering unit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	service := supervisorSystemdServiceName()
	legacyPresent := legacySupervisorTargetsCurrentHome(legacySupervisorSystemdServicePath())
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := ensureSupervisorServiceLogDir(data.LogPath); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	contentChanged := string(existing) != content
	active := supervisorSystemctlActive(service)
	if contentChanged && active {
		pid, ready, err := supervisorRunningPreserveSignalReady()
		if err != nil {
			fmt.Fprintf(stderr, "gc supervisor install: cannot verify active supervisor preserve-mode readiness: %v. Refusing systemd warm refresh because signaling an older supervisor can stop managed sessions. Stop or drain agents intentionally with 'gc supervisor stop --wait', then rerun 'gc supervisor install'.\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if !ready {
			fmt.Fprintf(stderr, "gc supervisor install: active supervisor pid %d does not have %s=1. Refusing systemd warm refresh because this first post-upgrade install would stop managed sessions. Stop or drain agents intentionally with 'gc supervisor stop --wait', then rerun 'gc supervisor install'.\n", pid, supervisorPreserveSessionsOnSignalEnv) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	if err := writeSupervisorServiceFile(path, []byte(content)); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: writing unit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	for _, args := range [][]string{
		{"--user", "daemon-reload"},
		{"--user", "enable", service},
	} {
		if err := supervisorSystemctlRun(args...); err != nil {
			var rollbackErr error
			if hadCurrent {
				rollbackErr = restorePreviousSupervisorSystemdInstall(path, service, existing, false)
			} else {
				rollbackErr = rollbackNewSupervisorSystemdInstall(path, service, false)
			}
			if rollbackErr != nil {
				fmt.Fprintf(stderr, "gc supervisor install: rollback after systemctl %s failure: %v\n", strings.Join(args, " "), rollbackErr) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintf(stderr, "gc supervisor install: systemctl %s: %v\n", strings.Join(args, " "), err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	if err := unloadLegacySupervisorSystemd(false); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if contentChanged && active {
		stopArgs, err := stopSupervisorSystemdForWarmRefresh(service)
		if err != nil {
			var rollbackErr error
			if hadCurrent {
				rollbackErr = restorePreviousSupervisorSystemdInstall(path, service, existing, true)
			} else {
				rollbackErr = rollbackNewSupervisorSystemdInstall(path, service, legacyPresent)
			}
			if rollbackErr != nil {
				fmt.Fprintf(stderr, "gc supervisor install: rollback after systemctl %s failure: %v\n", strings.Join(stopArgs, " "), rollbackErr) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintf(stderr, "gc supervisor install: systemctl %s: %v\n", strings.Join(stopArgs, " "), err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if err := cleanupSupervisorWorkspaceServicesForWarmRefresh(data.GCHome); err != nil {
			warnSupervisorSystemdWarmRefreshPreservedUnit(stderr, service)
			fmt.Fprintf(stderr, "gc supervisor install: workspace-service cleanup after systemctl %s: %v\n", strings.Join(stopArgs, " "), err) //nolint:errcheck // best-effort stderr
			return 1
		}
		_ = supervisorSystemctlRun("--user", "reset-failed", service)
		startArgs := []string{"--user", "start", service}
		if err := supervisorSystemctlRun(startArgs...); err != nil {
			warnSupervisorSystemdWarmRefreshPreservedUnit(stderr, service)
			fmt.Fprintf(stderr, "gc supervisor install: systemctl %s: %v\n", strings.Join(startArgs, " "), err) //nolint:errcheck // best-effort stderr
			return 1
		}
	} else if !active {
		args := []string{"--user", "start", service}
		if err := supervisorSystemctlRun(args...); err != nil {
			var rollbackErr error
			if hadCurrent {
				rollbackErr = restorePreviousSupervisorSystemdInstall(path, service, existing, true)
			} else {
				rollbackErr = rollbackNewSupervisorSystemdInstall(path, service, legacyPresent)
			}
			if rollbackErr != nil {
				fmt.Fprintf(stderr, "gc supervisor install: rollback after systemctl %s failure: %v\n", strings.Join(args, " "), rollbackErr) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintf(stderr, "gc supervisor install: systemctl %s: %v\n", strings.Join(args, " "), err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	if err := unloadLegacySupervisorSystemd(true); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: warning: %v\n", err) //nolint:errcheck // best-effort stderr
	} else {
		_ = supervisorSystemctlRun("--user", "daemon-reload")
	}

	ensureSupervisorLinger(stdout, stderr)

	fmt.Fprintf(stdout, "Installed systemd service: %s\n", path) //nolint:errcheck // best-effort stdout
	return 0
}

// ensureSupervisorLinger enables systemd user lingering for the current
// account so the installed --user supervisor unit (WantedBy=default.target)
// survives logout and starts at boot without an interactive login. Without
// linger, systemd-logind tears down the user manager on the last logout and
// stops the supervisor, freezing all claimed work until the next login
// (gascity#3683). Linger is an enhancement layered on an already-successful
// install: when it cannot be enabled (e.g. restrictive polkit, unresolved
// user) this loudly warns with the sudo remediation rather than failing the
// install.
func ensureSupervisorLinger(stdout, stderr io.Writer) {
	u, err := currentUserForSystemdHint()
	if err != nil || strings.TrimSpace(u.Username) == "" {
		fmt.Fprintf(stderr, "gc supervisor install: warning: could not resolve the current user to enable systemd lingering; the supervisor will stop on logout and freeze claimed work until next login. Enable it manually: 'sudo loginctl enable-linger <your-user>'.\n") //nolint:errcheck // best-effort stderr
		return
	}
	user := u.Username
	if supervisorLingerEnabled(user) {
		return
	}
	if err := supervisorLoginctlRun("enable-linger", user); err != nil {
		fmt.Fprintf(stderr, "gc supervisor install: warning: could not enable systemd lingering for %s (%v); the supervisor will stop on logout and freeze claimed work until next login. Enable it manually: 'sudo loginctl enable-linger %s'.\n", user, err, user) //nolint:errcheck // best-effort stderr
		return
	}
	fmt.Fprintf(stdout, "Enabled systemd lingering for %s so the supervisor survives logout.\n", user) //nolint:errcheck // best-effort stdout
}

// currentUsernameForSystemdHint returns the current username for use in the
// "loginctl enable-linger <user>" hint, falling back to "<your-user>" if
// the lookup fails so the message stays actionable. The osuser.Current
// lookup is reached via a package var so tests can exercise both
// branches.
func currentUsernameForSystemdHint() string {
	if u, err := currentUserForSystemdHint(); err == nil && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	return "<your-user>"
}

// currentUserForSystemdHint is overridable in tests.
var currentUserForSystemdHint = osuser.Current

func uninstallSupervisorSystemd(_ *supervisorServiceData, stdout, stderr io.Writer) int {
	sweepStaleIsolatedSupervisorServices(stderr)
	path := supervisorSystemdServicePath()
	service := supervisorSystemdServiceName()
	active := supervisorSystemctlActive(service)
	if active {
		if sockPath, _ := runningSupervisorSocket(); sockPath == "" {
			fmt.Fprintf(stderr, "gc supervisor uninstall: systemd service %s is active but the control socket is unavailable; run 'gc supervisor start' to re-adopt sessions, then retry uninstall\n", service) //nolint:errcheck // best-effort stderr
			return 1
		}
		// Socket-protocol stop, never the delegated redirect: uninstall is
		// cleaning up gc's OWN unit and must not stop an operator's
		// delegated unit as a side effect.
		if code := stopSupervisorViaSocket(stdout, stderr, true, 30*time.Second); code != 0 {
			return code
		}
	}
	_ = supervisorSystemctlRun("--user", "stop", service)
	_ = supervisorSystemctlRun("--user", "disable", service)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "gc supervisor uninstall: removing unit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := unloadLegacySupervisorSystemd(true); err != nil {
		fmt.Fprintf(stderr, "gc supervisor uninstall: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	_ = supervisorSystemctlRun("--user", "daemon-reload")
	fmt.Fprintf(stdout, "Uninstalled systemd service: %s\n", path) //nolint:errcheck // best-effort stdout
	return 0
}
