package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/logutil"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/platform/filelock"
	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sdnotify"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/telemetry"
	"github.com/gastownhall/gascity/internal/transcriptmeta"
	"github.com/gastownhall/gascity/internal/workspacesvc"
	"github.com/spf13/cobra"
)

func newSupervisorCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "supervisor",
		Short: "Manage the machine-wide supervisor",
		Long: `Manage the machine-wide supervisor.

The supervisor manages all registered cities from a single process,
hosting a unified API server. Use "gc init", "gc start", or "gc register"
to add cities.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(
		newSupervisorRunCmd(stdout, stderr),
		newSupervisorStartCmd(stdout, stderr),
		newSupervisorStopCmd(stdout, stderr),
		newSupervisorStatusCmd(stdout, stderr),
		newSupervisorReloadCmd(stdout, stderr),
		newSupervisorLogsCmd(stdout, stderr),
		newSupervisorInstallCmd(stdout, stderr),
		newSupervisorUninstallCmd(stdout, stderr),
	)
	return cmd
}

func newSupervisorStartCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the machine-wide supervisor in the background",
		Long: `Start the machine-wide supervisor in the background.

This forks "gc supervisor run", verifies it became ready, and returns.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doSupervisorStartJSON(stdout, stderr, jsonOut) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL summary")
	return cmd
}

func newSupervisorStopCmd(stdout, stderr io.Writer) *cobra.Command {
	var wait bool
	var waitTimeout time.Duration
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the machine-wide supervisor",
		Long: `Stop the running machine-wide supervisor and all its cities.

By default, returns as soon as the supervisor acknowledges the stop
request — shutdown continues asynchronously. Pass --wait to block
until the supervisor process has exited and released its
single-instance lock, which is what most callers that need
deterministic cleanup want (e.g., integration tests that then expect
to remove temp directories without racing against lingering
supervisor / controller subprocesses, or a 'gc supervisor start'
right after the stop). --wait waits for the control socket to stop
answering and then for the process to exit, within --wait-timeout,
except that the process always gets at least 10s after its socket
closes to finish shutting down. A supervisor process this host
cannot see (one in another PID namespace) is waited for only until
its socket stops answering.

Stopping the supervisor also stops the platform service that manages
it, and stop exits non-zero when that fails; with --wait, gc further
verifies on macOS that the launchd job is really gone before
returning, sharing the same --wait-timeout deadline, and fails when
it cannot confirm that. An operator stop also
disables the launchd job, so it will not come back at the next login
until 'gc supervisor install' — or 'gc start', which routes through
install — re-enables it.

When GC_SUPERVISOR_SYSTEMD_UNIT is set, stop is delegated to
'systemctl [--user] stop <unit>' instead of the control-socket stop.
The systemctl invocation is synchronous and bounded by --wait-timeout
whether or not --wait is set, gc then verifies a previously-running
supervisor actually exited (failing with its PID when the unit does
not manage it), and stop with nothing running still exits 1.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if stopSupervisorWithWaitJSON(stdout, stderr, wait, waitTimeout, jsonOut) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait for the supervisor to finish stopping all managed cities and for its process to exit before returning")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 30*time.Second, "Maximum time to wait when --wait is set, except that the supervisor process gets at least 10s to exit after its socket closes (in delegated mode, bounds the synchronous systemctl stop regardless of --wait)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL summary")
	return cmd
}

func newSupervisorStatusCmd(stdout, stderr io.Writer) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Check if the supervisor is running",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if supervisorStatusWithOptions(stdout, stderr, asJSON) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	return cmd
}

// supervisorLogTeeEnv, when set to "0" in the supervisor's environment,
// disables teeing `gc supervisor run` output into the supervisor log file so
// the service manager's log (e.g. journald under systemd) is the single
// sink. Any other value, including unset, keeps the default tee behavior.
const supervisorLogTeeEnv = "GC_SUPERVISOR_LOG_TEE"

// supervisorLogTeeDisabled reports whether GC_SUPERVISOR_LOG_TEE=0 opts the
// supervisor out of teeing its output into the supervisor log file.
func supervisorLogTeeDisabled() bool {
	return os.Getenv(supervisorLogTeeEnv) == "0"
}

// openSupervisorLogForTee opens the supervisor log file in append mode for
// runSupervisor to tee output into.
func openSupervisorLogForTee() (*os.File, error) {
	f, err := os.OpenFile(supervisorLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("opening supervisor log %s: %w", supervisorLogPath(), err)
	}
	return f, nil
}

// shouldTeeSupervisorLog reports whether w is distinct from supervisor.log.
// Service managers and manual background start can hand this process
// fd-backed stdout/stderr that already append to supervisor.log while still
// carrying cosmetic names like /dev/stdout. Compare open file identity instead
// of names so those paths do not double-log.
func shouldTeeSupervisorLog(w io.Writer, logFile *os.File) bool {
	if w == nil || logFile == nil {
		return false
	}
	wf, ok := fileWriterForSupervisorLog(w)
	if !ok {
		return true
	}
	same, err := sameOpenFile(wf, logFile)
	if err != nil {
		return true
	}
	return !same
}

func fileWriterForSupervisorLog(w io.Writer) (*os.File, bool) {
	switch v := w.(type) {
	case *os.File:
		return v, true
	case *switchableWriter:
		if v == nil || v.target == nil {
			return nil, false
		}
		return fileWriterForSupervisorLog(v.target)
	default:
		return nil, false
	}
}

func sameOpenFile(a, b *os.File) (bool, error) {
	aInfo, err := a.Stat()
	if err != nil {
		return false, err
	}
	bInfo, err := b.Stat()
	if err != nil {
		return false, err
	}
	return os.SameFile(aInfo, bInfo), nil
}

// supervisorLockPath returns the path of the supervisor instance lock
// file. The file's existence (independent of the flock held on it) is
// evidence that a supervisor instance ran on this machine before.
func supervisorLockPath() string {
	return filepath.Join(supervisor.RuntimeDir(), "supervisor.lock")
}

// acquireSupervisorLock takes an exclusive flock on the supervisor lock file.
func acquireSupervisorLock() (*os.File, error) {
	dir := supervisor.RuntimeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating runtime dir: %w", err)
	}
	path := supervisorLockPath()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening supervisor lock: %w", err)
	}
	if _, err := filelock.Acquire(f, filelock.Options{Mode: filelock.Exclusive, NonBlocking: true, Label: path}); err != nil {
		f.Close() //nolint:errcheck
		if errors.Is(err, filelock.ErrBusy) {
			return nil, errSupervisorLockHeld
		}
		return nil, fmt.Errorf("locking supervisor lock: %w", err)
	}
	return f, nil
}

// errSupervisorLockHeld is acquireSupervisorLock's error when another
// supervisor instance holds the single-instance lock.
var errSupervisorLockHeld = errors.New("supervisor already running")

func guardSupervisorSocketDir(dir string) {
	if !isTestBinary() {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	hostGC := filepath.Join(home, ".gc")
	if strings.HasPrefix(dir, hostGC+string(filepath.Separator)) || dir == hostGC {
		panic("supervisorSocketPath: refusing to connect to host supervisor socket during tests")
	}
}

// supervisorSocketPathForDir resolves the supervisor control endpoint inside
// dir, falling back to a deterministic short path when the canonical one would
// exceed the platform's endpoint length limit.
func supervisorSocketPathForDir(dir string) string {
	guardSupervisorSocketDir(dir)
	canonical := filepath.Join(dir, "supervisor.sock")
	if len(canonical) <= localsocket.PathLimit {
		return canonical
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(localsocket.FallbackDir("gascity-supervisor"), fmt.Sprintf("%x.sock", sum[:16]))
}

func supervisorSocketPathCandidates() []string {
	paths := []string{supervisorSocketPathForDir(supervisor.RuntimeDir())}
	defaultPath := supervisorSocketPathForDir(supervisor.DefaultHome())
	if defaultPath != paths[0] {
		paths = append(paths, defaultPath)
	}
	return paths
}

// supervisorSocketPath returns the path to the supervisor control socket.
//
// Guard: in test binaries, the resolved path must not point to the host's
// real runtime directory. The DefaultHome/RuntimeDir guards catch most
// cases, but this adds defense-in-depth for the socket specifically.
func supervisorSocketPath() string {
	return supervisorSocketPathCandidates()[0]
}

// startSupervisorSocket creates the supervisor control endpoint at the given
// path and handles ping/stop/reload commands. Unlike startControllerSocket
// (which constructs its own path), this binds to the exact path provided.
type reconcileRequest struct {
	done chan struct{}
	// writeAuthKeys, set only by the reload-report socket verb, receives the
	// reload's write-auth key outcome (see reportWriteAuthKeys).
	writeAuthKeys chan writeAuthKeyReload
}

type supervisorShutdownMode int32

const (
	supervisorShutdownNone supervisorShutdownMode = iota
	supervisorShutdownPreserveSessions
	supervisorShutdownDestructive
)

const supervisorPreserveSessionsOnSignalEnv = "GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL"

// supervisorOmitProviderCredsEnv, when set to "1" at the time the supervisor
// service file is generated, causes env vars matched by the shared
// provider-credential predicate to be excluded from the generated launchd
// plist or systemd unit. The source of truth is internal/processenv. Default
// behavior is unchanged.
// When opted out, the user is responsible for delivering provider creds to
// the supervisor's environment via some other mechanism (e.g. a wrapper
// around `gc supervisor run` that sources a credentials file).
const supervisorOmitProviderCredsEnv = "GC_SUPERVISOR_OMIT_PROVIDER_CREDS"

// 32768 is the Linux kernel default for net.ipv4.ip_local_port_range lower bound.
const supervisorEphemeralPortWarningThreshold = 32768

var supervisorShutdownSettleDelay = 50 * time.Millisecond

var supervisorSignalNotify = signal.Notify

// supervisorLoadConfig follows the package's test-double convention; tests
// that replace it must not run in parallel.
var supervisorLoadConfig = supervisor.LoadConfig

// supervisorHardExitCodeRepeatedShutdown is the exit code for repeated
// destructive shutdown escalation. 130 approximates the shell SIGINT
// convention; the supervisor does not retain which destructive signal caused
// the escalation.
const supervisorHardExitCodeRepeatedShutdown = 130

// supervisorExitCodePortInUse is returned when the API port is already bound
// by another supervisor. Only one supervisor may own the port machine-wide, so
// a collision means this process is a duplicate install. The generated systemd
// unit lists this code in RestartPreventExitStatus so the duplicate exits once
// with a clear diagnostic instead of crash-looping on the shared port forever.
const supervisorExitCodePortInUse = 3

// supervisorAddrInUse reports whether err indicates the listen address was
// already bound (EADDRINUSE) — the signature of a second supervisor competing
// for the shared API port, as opposed to any other listen failure.
func supervisorAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

// supervisorPortInUseMessage returns the loud, actionable diagnostic emitted
// when the API port is already held by another gc supervisor (confirmed by
// supervisorRespondingGCSupervisor). It names the address and both remedies
// so a duplicate install fails legibly instead of emitting an opaque "bind:
// address already in use" on every restart.
//
// The restart-behavior line is platform-conditioned: on systemd,
// RestartPreventExitStatus (see supervisorExitCodePortInUse) actually stops
// the restart loop, but launchd's KeepAlive has no per-exit-code equivalent —
// any nonzero exit is "Crashed" and gets restarted regardless — so claiming
// "without restart" on darwin would be false.
func supervisorPortInUseMessage(addr, configPath string) string {
	restartBehavior := "This instance is a duplicate and is exiting without restart."
	if supervisorRuntimeGOOS == "darwin" {
		restartBehavior = "This instance is a duplicate. launchd will keep restarting it " +
			"regardless of exit code (macOS has no RestartPreventExitStatus equivalent) " +
			"until you resolve the collision below."
	}
	return fmt.Sprintf(
		"gc supervisor: API address %s is already in use.\n"+
			"Another gc supervisor already owns this port — only one supervisor may run per machine.\n"+
			"%s To resolve, either:\n"+
			"  - stop the other supervisor (gc supervisor stop) before starting this one, or\n"+
			"  - give this supervisor its own port: set [supervisor] port = <N> in %s\n",
		addr, restartBehavior, configPath)
}

// supervisorHealthProbeTimeout bounds how long we wait for a /health response
// when confirming that an EADDRINUSE binder is actually another gc
// supervisor. Short enough to not stall startup on a dead or foreign binder.
// Overridable for tests.
var supervisorHealthProbeTimeout = 2 * time.Second

// supervisorRespondingGCSupervisor reports whether the process bound to addr
// answers like a gc supervisor. Overridable for tests.
//
// EADDRINUSE only proves *something* is bound to addr — it does not prove
// that something is another gc supervisor. The genuine same-GC_HOME
// duplicate is already caught earlier by acquireSupervisorLock's exclusive
// flock, so by the time we reach the port collision, the binder is either a
// different user's gc supervisor (a true duplicate) or an unrelated foreign
// process that happens to hold the shared port. Only a positive /health
// identification justifies the exit-3 duplicate path (and, on systemd,
// refusing to restart); anything else falls through to the current
// self-healing exit-1 behavior so a transient or foreign binder recovers via
// normal restart instead of a sticky outage.
var supervisorRespondingGCSupervisor = func(addr string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), supervisorHealthProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort close
	if resp.StatusCode/100 != 2 {
		return false
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body); err != nil {
		return false
	}
	return body.Status == "ok"
}

// supervisorHardExit terminates the supervisor immediately. It intentionally
// bypasses graceful cleanup and may leave managed sessions or child processes
// alive for operator recovery. Overridable for tests.
var supervisorHardExit = func(stderr io.Writer, code int) {
	if stderr == nil {
		stderr = os.Stderr
	}
	fmt.Fprintln(stderr, "gc supervisor: repeated shutdown request received; exiting immediately") //nolint:errcheck
	os.Exit(code)
}

func supervisorPreserveSessionsOnSignal() bool {
	return os.Getenv(supervisorPreserveSessionsOnSignalEnv) == "1"
}

func supervisorShutdownModeForSignal(sig os.Signal) supervisorShutdownMode {
	if sig == syscall.SIGTERM && supervisorPreserveSessionsOnSignal() {
		return supervisorShutdownPreserveSessions
	}
	return supervisorShutdownDestructive
}

type supervisorShutdownController struct {
	mode                 atomic.Int32
	destructiveRequested atomic.Bool
	destructiveOnce      sync.Once
	destructiveCh        chan struct{}
}

func newSupervisorShutdownController() *supervisorShutdownController {
	return &supervisorShutdownController{destructiveCh: make(chan struct{})}
}

// shutdownTrigger carries the attribution for a supervisor shutdown so
// the requestShutdown wrapper can log and emit it before the context is
// canceled. Source values are "signal" or "socket_stop".
type shutdownTrigger struct {
	Source     string
	Signal     string
	ClientAddr string
}

// supervisorShutdownModeName returns the stable string for a shutdown
// mode, used in log lines and structured event payloads.
func supervisorShutdownModeName(mode supervisorShutdownMode) string {
	switch mode {
	case supervisorShutdownPreserveSessions:
		return "preserve_sessions"
	case supervisorShutdownDestructive:
		return "destructive"
	default:
		return "unknown"
	}
}

func requestSupervisorShutdown(stderr io.Writer, rec events.Recorder, shutdownCtl *supervisorShutdownController, cancel context.CancelFunc, mode supervisorShutdownMode, trigger shutdownTrigger) bool {
	modeName := supervisorShutdownModeName(mode)
	// Plain-text breadcrumb to stderr -> ~/.gc/supervisor.log via the
	// launchd/systemd-redirected stream. This is the canonical place
	// operators look after an unexpected graceful exit.
	fmt.Fprintf(stderr, "gc supervisor: shutdown requested: source=%s signal=%q client=%q mode=%s\n", //nolint:errcheck
		trigger.Source, trigger.Signal, trigger.ClientAddr, modeName)
	if rec != nil {
		payload := api.SupervisorShutdownPayload{
			Source:     trigger.Source,
			Signal:     trigger.Signal,
			ClientAddr: trigger.ClientAddr,
			Mode:       modeName,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintf(stderr, "gc supervisor: marshal shutdown event: %v\n", err) //nolint:errcheck
		} else {
			rec.Record(events.Event{
				Type:    events.SupervisorShutdownRequested,
				Actor:   "supervisor",
				Subject: "supervisor",
				Payload: raw,
			})
		}
	}
	repeatedDestructive := shutdownCtl.request(mode)
	if !repeatedDestructive {
		cancel()
	}
	return repeatedDestructive
}

// emitSupervisorStarted records the supervisor.started event with
// restart-cause attribution and mirrors it on the OTel log path.
// previousExit is one of the supervisor.PreviousExit* classifications
// describing how the previous supervisor instance exited. detail, when
// non-nil, explains an otherwise ambiguous classification (an unknown
// from an unremovable handoff token); it is surfaced only on the stderr
// breadcrumb — the wire payload carries the classification alone.
func emitSupervisorStarted(stderr io.Writer, rec events.Recorder, previousExit string, detail error) {
	// Plain-text breadcrumb to stderr -> ~/.gc/supervisor.log, mirroring
	// the shutdown-attribution breadcrumb so operators can correlate
	// start cause with the previous exit without parsing events.jsonl.
	if detail != nil {
		fmt.Fprintf(stderr, "gc supervisor: started: previous_exit=%s reason=%v\n", previousExit, detail) //nolint:errcheck
	} else {
		fmt.Fprintf(stderr, "gc supervisor: started: previous_exit=%s\n", previousExit) //nolint:errcheck
	}
	if rec != nil {
		payload := api.SupervisorStartedPayload{PreviousExit: previousExit}
		raw, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintf(stderr, "gc supervisor: marshal started event: %v\n", err) //nolint:errcheck
		} else {
			rec.Record(events.Event{
				Type:    events.SupervisorStarted,
				Actor:   "supervisor",
				Subject: "supervisor",
				Payload: raw,
			})
		}
	}
	telemetry.RecordSupervisorStarted(context.Background(), previousExit)
}

func supervisorSignalLoop(sigCh <-chan os.Signal, done <-chan struct{}, requestShutdown func(supervisorShutdownMode, shutdownTrigger) bool, requestReconcile func(), stderr io.Writer) {
	for {
		select {
		case sig := <-sigCh:
			if sig == nil {
				continue
			}
			if sig == syscall.SIGHUP {
				requestReconcile()
				continue
			}
			mode := supervisorShutdownModeForSignal(sig)
			if requestShutdown(mode, shutdownTrigger{
				Source: "signal",
				Signal: sig.String(),
			}) {
				supervisorHardExit(stderr, supervisorHardExitCodeRepeatedShutdown)
				return
			}
		case <-done:
			return
		}
	}
}

// request records shutdown intent and reports whether this is a repeated
// destructive shutdown request. Signal callers use a repeated destructive
// request as the hard-exit trigger; socket callers keep the request local.
func (c *supervisorShutdownController) request(mode supervisorShutdownMode) bool {
	if mode == supervisorShutdownDestructive {
		if !c.destructiveRequested.CompareAndSwap(false, true) {
			return true
		}
		c.mode.Store(int32(supervisorShutdownDestructive))
		c.destructiveOnce.Do(func() {
			if c.destructiveCh != nil {
				close(c.destructiveCh)
			}
		})
		return false
	}
	if mode == supervisorShutdownPreserveSessions {
		c.mode.CompareAndSwap(int32(supervisorShutdownNone), int32(supervisorShutdownPreserveSessions))
	}
	return false
}

func (c *supervisorShutdownController) preservesSessions() bool {
	if c.destructiveRequested.Load() {
		return false
	}
	return supervisorShutdownMode(c.mode.Load()) == supervisorShutdownPreserveSessions
}

func (c *supervisorShutdownController) preservesSessionsAfterSettle(timeout time.Duration) bool {
	if !c.preservesSessions() || timeout <= 0 {
		return c.preservesSessions()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.destructiveCh:
		return false
	case <-timer.C:
		return c.preservesSessions()
	}
}

var (
	supervisorReloadQueueTimeout = 5 * time.Second
	supervisorReloadWaitTimeout  = 5 * time.Minute
)

// shutdownState tracks the supervisor's shutdown progress so socket
// handlers can report the final result to --wait clients. done is closed
// when shutdown has finished (successful or not). err is populated (may
// be nil on clean shutdown) before done is closed.
type shutdownState struct {
	done chan struct{}
	err  atomic.Pointer[shutdownResult]
}

type shutdownResult struct {
	err error
}

func supervisorShutdownExitCode(shutErr error) int {
	if shutErr != nil {
		return 1
	}
	return 0
}

func newShutdownState() *shutdownState {
	return &shutdownState{done: make(chan struct{})}
}

// finish records the shutdown result and closes done. Safe to call once.
func (s *shutdownState) finish(err error) {
	s.err.Store(&shutdownResult{err: err})
	close(s.done)
}

func startSupervisorSocket(sockPath string, requestShutdown func(supervisorShutdownMode, shutdownTrigger) bool, reconcileCh chan reconcileRequest, shut *shutdownState) (net.Listener, error) {
	// The supervisor runtime directory is state gc creates and owns, so the
	// endpoint asks for owner-only protection: a 0600 socket on Unix, an
	// owner-only DACL on the directory it is bound in on Windows.
	lis, err := localsocket.Listen(sockPath, localsocket.Options{DirMode: 0o700, SocketMode: 0o600})
	if err != nil {
		return nil, fmt.Errorf("listening on supervisor socket: %w", err)
	}
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				// Permanent close — exit loop.
				if errors.Is(err, net.ErrClosed) {
					return
				}
				// Transient error — log and continue.
				fmt.Fprintf(os.Stderr, "gc supervisor: socket accept: %v\n", err) //nolint:errcheck
				continue
			}
			go handleSupervisorConn(conn, requestShutdown, reconcileCh, shut)
		}
	}()
	return lis, nil
}

// handleSupervisorConn reads from a connection and dispatches commands.
// Supported: "stop" (shutdown), "ping" (liveness check, returns PID),
// "reload" (trigger immediate reconciliation of all cities), and
// "reload-report" (the same reload, answered with a JSON report that includes
// the write-auth key outcome; see supervisorReloadReportCommand), plus any
// platform-specific command handled by handlePlatformSupervisorConnCommand.
//
// For "stop", the handler first sends "ok\n" (backward compatible ACK),
// then — if the client keeps the connection open — blocks until shutdown
// completes and sends a second line "done:ok\n" or "done:err:<detail>\n"
// so --wait clients can distinguish clean shutdown from partial failure.
func handleSupervisorConn(conn net.Conn, requestShutdown func(supervisorShutdownMode, shutdownTrigger) bool, reconcileCh chan reconcileRequest, shut *shutdownState) {
	defer conn.Close()                                     //nolint:errcheck
	conn.SetReadDeadline(time.Now().Add(60 * time.Second)) //nolint:errcheck
	scanner := bufio.NewScanner(conn)
	if scanner.Scan() {
		switch scanner.Text() {
		case "stop":
			peer := ""
			if addr := conn.RemoteAddr(); addr != nil {
				peer = addr.String()
			}
			handleSupervisorShutdownConn(conn, requestShutdown, shut, supervisorShutdownDestructive, shutdownTrigger{
				Source:     "socket_stop",
				ClientAddr: peer,
			})
			// One command per connection — return explicitly instead of
			// falling through to scanner.Scan() again. The read deadline
			// would close us anyway, but this makes the contract explicit.
			return
		case "ping":
			fmt.Fprintf(conn, "%d\n", os.Getpid()) //nolint:errcheck
		case "reload":
			req := reconcileRequest{done: make(chan struct{})}
			select {
			case reconcileCh <- req:
			case <-time.After(supervisorReloadQueueTimeout):
				conn.Write([]byte("busy\n")) //nolint:errcheck
				return
			}
			select {
			case <-req.done:
				conn.Write([]byte("ok\n")) //nolint:errcheck
			case <-time.After(supervisorReloadWaitTimeout):
				conn.Write([]byte("timeout\n")) //nolint:errcheck
			}
		case supervisorReloadReportCommand:
			handleSupervisorReloadReport(conn, reconcileCh)
		default:
			if handlePlatformSupervisorConnCommand(scanner.Text(), conn, requestShutdown, shut) {
				return
			}
		}
	}
}

func handleSupervisorShutdownConn(conn net.Conn, requestShutdown func(supervisorShutdownMode, shutdownTrigger) bool, shut *shutdownState, mode supervisorShutdownMode, trigger shutdownTrigger) {
	_ = requestShutdown(mode, trigger)
	if _, err := conn.Write([]byte("ok\n")); err != nil {
		return
	}
	if shut == nil {
		return
	}
	// Wait for shutdown to complete (or client to disconnect) so we can report
	// the final result.
	conn.SetWriteDeadline(time.Now().Add(5 * time.Minute)) //nolint:errcheck
	select {
	case <-shut.done:
	case <-time.After(5 * time.Minute):
		return
	}
	res := shut.err.Load()
	if res == nil || res.err == nil {
		conn.Write([]byte("done:ok\n")) //nolint:errcheck
		return
	}
	// Collapse newlines in the error so the protocol stays line-oriented.
	msg := strings.ReplaceAll(res.err.Error(), "\n", "; ")
	fmt.Fprintf(conn, "done:err:%s\n", msg) //nolint:errcheck
}

// supervisorAlive checks whether the supervisor is running by pinging
// the control socket. Returns the PID if alive, 0 otherwise.
func supervisorAlive() int {
	_, pid := runningSupervisorSocket()
	return pid
}

func runningSupervisorSocket() (string, int) {
	for _, sockPath := range supervisorSocketPathCandidates() {
		if pid := supervisorAliveAtPath(sockPath); pid != 0 {
			return sockPath, pid
		}
	}
	return "", 0
}

func supervisorAliveAtPath(sockPath string) int {
	return supervisorAliveAtPathUntil(sockPath, time.Now().Add(3*time.Second))
}

// supervisorAliveAtPathUntil is supervisorAliveAtPath with a total budget.
// Dial and read timeouts are each capped to the remaining time before
// deadline so a wedged socket cannot stretch the probe beyond the caller's
// wait budget.
func supervisorAliveAtPathUntil(sockPath string, deadline time.Time) int {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 0
	}
	dialTimeout := 500 * time.Millisecond
	if dialTimeout > remaining {
		dialTimeout = remaining
	}
	conn, err := localsocket.Dial(sockPath, dialTimeout)
	if err != nil {
		return 0
	}
	defer conn.Close()           //nolint:errcheck
	conn.Write([]byte("ping\n")) //nolint:errcheck
	readDeadline := time.Now().Add(2 * time.Second)
	if readDeadline.After(deadline) {
		readDeadline = deadline
	}
	conn.SetReadDeadline(readDeadline) //nolint:errcheck
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || n == 0 {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		return 0
	}
	return pid
}

// stopSupervisor sends a stop command to the running supervisor and returns
// as soon as the supervisor acknowledges. Shutdown continues asynchronously.
// Callers that need to block until the supervisor process has actually
// exited should use stopSupervisorWithWait(stdout, stderr, true, timeout).
func stopSupervisor(stdout, stderr io.Writer) int {
	return stopSupervisorWithWait(stdout, stderr, false, 0)
}

// stopSupervisorWithWait is stopSupervisor with an optional wait-for-exit
// phase. When wait is true, after the supervisor ACKs the stop command the
// function keeps the control connection open and reads the post-shutdown
// status line (done:ok or done:err:<detail>) that runSupervisor emits once
// every managed city has quiesced. If the supervisor predates that protocol
// or drops the connection early, we fall back to polling the socket until
// it stops answering. This is the shape tests and shell scripts want: on
// return, the supervisor has fully shut down and any failure is visible.
//
// It also unloads the platform service (without removing the unit file) after
// the supervisor acknowledges the destructive socket stop, so launchd/systemd
// will not restart it when the process exits.
//
// When GC_SUPERVISOR_SYSTEMD_UNIT is set, the stop is redirected to the
// delegated unit instead of the socket protocol. Callers that must stop
// gc's OWN supervisor regardless of delegation (e.g. uninstall cleaning
// up gc's legacy unit) use stopSupervisorViaSocket directly.
func stopSupervisorWithWait(stdout, stderr io.Writer, wait bool, waitTimeout time.Duration) int {
	return stopSupervisorWithWaitJSON(stdout, stderr, wait, waitTimeout, false)
}

func stopSupervisorWithWaitJSON(stdout, stderr io.Writer, wait bool, waitTimeout time.Duration, jsonOut bool) int {
	delegation, delegated, err := supervisorSystemdDelegation()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor stop: %v\n", err) //nolint:errcheck
		return 1
	}
	if delegated {
		return delegatedSupervisorStop(delegation, stdout, stderr, wait, waitTimeout, jsonOut)
	}
	return stopSupervisorViaSocketJSON(stdout, stderr, wait, waitTimeout, jsonOut)
}

// stopSupervisorViaSocket drives the control-socket stop protocol against
// gc's own supervisor, ignoring any configured systemd delegation. It is
// the stop path for internal cleanup of gc-owned services (uninstall),
// which must never stop the operator's delegated unit as a side effect.
func stopSupervisorViaSocket(stdout, stderr io.Writer, wait bool, waitTimeout time.Duration) int {
	return stopSupervisorViaSocketJSON(stdout, stderr, wait, waitTimeout, false)
}

func stopSupervisorViaSocketJSON(stdout, stderr io.Writer, wait bool, waitTimeout time.Duration, jsonOut bool) int {
	sockPath, pid := runningSupervisorSocket()
	if sockPath == "" {
		fmt.Fprintln(stderr, "gc supervisor stop: supervisor is not running") //nolint:errcheck
		return 1
	}
	// Identify the process now, while it is alive, so --wait can tell when
	// that process — not a recycled PID — has exited.
	var processAlive func() bool
	if wait {
		processAlive = supervisorProcessWatch(pid)
	}
	conn, err := localsocket.Dial(sockPath, 2*time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "gc supervisor stop: supervisor is not running") //nolint:errcheck
		return 1
	}
	defer conn.Close() //nolint:errcheck
	return stopSupervisorConnForProcessJSON(conn, sockPath, pid, processAlive, stdout, stderr, wait, waitTimeout, jsonOut)
}

// stopSupervisorConnForProcessJSON drives the stop protocol over conn; with
// wait set it also waits for the process processAlive watches to exit.
func stopSupervisorConnForProcessJSON(conn net.Conn, sockPath string, pid int, processAlive func() bool, stdout, stderr io.Writer, wait bool, waitTimeout time.Duration, jsonOut bool) int {
	reader, err := requestSupervisorSocketCommand(conn, "stop")
	if err != nil {
		fmt.Fprintln(stderr, "gc supervisor stop: no acknowledgment from supervisor") //nolint:errcheck
		return 1
	}
	if !jsonOut {
		fmt.Fprintln(stdout, "Supervisor stopping...") //nolint:errcheck
	}
	serviceErr := unloadSupervisorServiceHook()
	if !wait {
		if serviceErr != nil {
			fmt.Fprintf(stderr, "gc supervisor stop: platform service did not stop durably: %v\n", serviceErr) //nolint:errcheck
			return 1
		}
		if jsonOut {
			return writeSupervisorStopSuccess(stdout, stderr, wait)
		}
		return 0
	}
	if waitTimeout <= 0 {
		waitTimeout = 30 * time.Second
	}

	// Wait for the supervisor's post-shutdown status line. An older
	// supervisor binary won't send one; the connection will just close.
	// Treat EOF / timeout / unexpected input as "fall back to polling".
	deadline := time.Now().Add(waitTimeout)
	conn.SetReadDeadline(deadline) //nolint:errcheck
	statusLine, statusErr := reader.ReadString('\n')
	switch {
	case statusErr == nil:
		line := strings.TrimSpace(statusLine)
		switch {
		case line == "done:ok":
			// Confirm the socket actually goes away, but with a small
			// budget — the server already told us shutdown finished.
			if err := waitForSupervisorExitUntil(sockPath, time.Now().Add(5*time.Second)); err != nil {
				fmt.Fprintf(stderr, "gc supervisor stop: %v\n", err) //nolint:errcheck
				return 1
			}
			return finishSupervisorStopWait(stdout, stderr, pid, processAlive, deadline, serviceErr, jsonOut)
		case strings.HasPrefix(line, "done:err:"):
			fmt.Fprintf(stderr, "gc supervisor stop: %s\n", strings.TrimPrefix(line, "done:err:")) //nolint:errcheck
			return 1
		default:
			fmt.Fprintf(stderr, "gc supervisor stop: unexpected status %q\n", line) //nolint:errcheck
			// Still make sure the process actually goes away.
			if err := waitForSupervisorExitUntil(sockPath, deadline); err != nil {
				fmt.Fprintf(stderr, "gc supervisor stop: %v\n", err) //nolint:errcheck
				return 1
			}
			return 1
		}
	case errors.Is(statusErr, io.EOF):
		// Older supervisor — no done:* line. Fall through to polling.
	default:
		// Likely i/o deadline hit on ReadString. The absolute deadline is
		// already consumed, so the fall-through waitForSupervisorExitUntil
		// will surface the timeout error directly — there is no additional
		// budget to retry the probe.
	}

	if err := waitForSupervisorExitUntil(sockPath, deadline); err != nil {
		fmt.Fprintf(stderr, "gc supervisor stop: %v\n", err) //nolint:errcheck
		return 1
	}
	return finishSupervisorStopWait(stdout, stderr, pid, processAlive, deadline, serviceErr, jsonOut)
}

// supervisorStopProcessExitGrace is the least time stop --wait gives the
// supervisor process to exit once its control socket is gone, however little
// of the --wait-timeout deadline is left. The process outlives its socket:
// after done:ok it keeps the socket for 0.5s, then drains HTTP streams for up
// to 5s and stops pprof for up to 2s before it exits and frees its
// single-instance lock. The stop command's help text, and
// docs/reference/cli.md generated from it, state this grace as 10s. A
// variable so tests can shorten it.
var supervisorStopProcessExitGrace = 10 * time.Second

// finishSupervisorStopWait completes stop --wait once the supervisor's control
// socket is gone: it waits for the supervisor process to exit, confirms the
// platform service stopped, and reports the stop. stopSupervisorViaSocketJSON
// calls it only when wait is set, so its JSON result always has "wait": true.
func finishSupervisorStopWait(stdout, stderr io.Writer, pid int, processAlive func() bool, deadline time.Time, serviceErr error, jsonOut bool) int {
	processDeadline := deadline
	if graceEnd := time.Now().Add(supervisorStopProcessExitGrace); graceEnd.After(processDeadline) {
		processDeadline = graceEnd
	}
	if err := waitForSupervisorProcessExitUntil(pid, processAlive, processDeadline); err != nil {
		fmt.Fprintf(stderr, "gc supervisor stop: %v\n", err) //nolint:errcheck
		return 1
	}
	if serviceErr != nil {
		fmt.Fprintf(stderr, "gc supervisor stop: platform service did not stop durably: %v\n", serviceErr) //nolint:errcheck
		return 1
	}
	// The launchd check keeps the --wait-timeout deadline, as the stop help
	// says; once the grace has run past it, the check gets one probe
	// (ga-zfb3bd).
	if err := verifySupervisorServiceStoppedHook(deadline); err != nil {
		fmt.Fprintf(stderr, "gc supervisor stop: platform service did not stop durably: %v\n", err) //nolint:errcheck
		return 1
	}
	if jsonOut {
		return writeSupervisorStopSuccess(stdout, stderr, true)
	}
	fmt.Fprintln(stdout, "Supervisor stopped.") //nolint:errcheck
	return 0
}

var (
	supervisorSocketAckTimeout        = 10 * time.Second
	errSupervisorSocketNoAckBeforeEOF = errors.New("supervisor closed the socket without acknowledging")
)

func requestSupervisorSocketCommand(conn net.Conn, command string) (*bufio.Reader, error) {
	if _, err := io.WriteString(conn, command+"\n"); err != nil {
		return nil, err
	}
	conn.SetReadDeadline(time.Now().Add(supervisorSocketAckTimeout)) //nolint:errcheck
	reader := bufio.NewReader(conn)
	ackLine, err := reader.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && ackLine == "" {
			return nil, errSupervisorSocketNoAckBeforeEOF
		}
		if ackLine != "" {
			return nil, fmt.Errorf("reading acknowledgment %q: %w", strings.TrimSpace(ackLine), err)
		}
		return nil, err
	}
	if strings.TrimSpace(ackLine) != "ok" {
		return nil, fmt.Errorf("unexpected acknowledgment %q", strings.TrimSpace(ackLine))
	}
	return reader, nil
}

// supervisorProcessWatch identifies the supervisor process pid while it is
// alive and returns a probe that reports whether that same process is still
// running. It returns nil — nothing to wait for — when pid is not a running
// `gc supervisor run` process this host can see (a supervisor in another PID
// namespace answering on a shared socket, a PID already gone). A variable so
// tests can model a supervisor's exit.
var supervisorProcessWatch = func(pid int) func() bool {
	if pid <= 0 {
		return nil
	}
	matched, err := pidutil.AliveWithCmdline(pid, func(argv []string) bool {
		return pidutil.ArgvContainsSequence(argv, "supervisor", "run")
	})
	if err != nil || !matched {
		return nil
	}
	startTime, err := pidutil.StartTime(pid)
	if err != nil {
		return nil
	}
	return func() bool { return pidutil.AliveWithStartTime(pid, startTime) }
}

// waitForSupervisorProcessExitUntil waits for the supervisor process to exit.
// Its control socket closes before it has finished shutting down — the HTTP
// server still drains open streams, and the single-instance lock is released
// only when the process exits — so a stop that returned on the socket alone
// let the next `gc supervisor start` find the lock held. alive is
// supervisorProcessWatch's probe; nil means there is nothing to wait for.
func waitForSupervisorProcessExitUntil(pid int, alive func() bool, deadline time.Time) error {
	if alive == nil {
		return nil
	}
	start := time.Now()
	for alive() {
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out after %s waiting for supervisor PID %d to exit", time.Since(start).Round(time.Millisecond), pid)
		}
		sleep := 50 * time.Millisecond
		if remaining := time.Until(deadline); remaining < sleep {
			sleep = remaining
		}
		if sleep > 0 {
			time.Sleep(sleep)
		}
	}
	return nil
}

func writeSupervisorStopSuccess(stdout, stderr io.Writer, wait bool) int {
	return writeLifecycleActionJSONOrExit(stdout, stderr, "gc supervisor stop", lifecycleActionJSON{
		Command: "supervisor stop",
		Action:  "stop",
		Message: "Supervisor stopped.",
		Wait:    lifecycleBoolPtr(wait),
	})
}

// waitForSupervisorExitUntil polls the supervisor socket until it stops
// answering (i.e., supervisorAliveAtPathUntil returns 0), or until the
// absolute deadline elapses. Each probe is capped to the remaining budget
// so a half-open socket cannot stretch the total wait past the deadline.
// The original total budget is reconstructed for the timeout error so
// operators can see which budget was exhausted in CI logs.
func waitForSupervisorExitUntil(sockPath string, deadline time.Time) error {
	startBudget := time.Until(deadline)
	for {
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %s waiting for supervisor at %s to exit", startBudget, sockPath)
		}
		if supervisorAliveAtPathUntil(sockPath, deadline) == 0 {
			return nil
		}
		remaining := time.Until(deadline)
		sleep := 100 * time.Millisecond
		if sleep > remaining {
			sleep = remaining
		}
		if sleep <= 0 {
			continue
		}
		time.Sleep(sleep)
	}
}

func supervisorStatusWithOptions(stdout, stderr io.Writer, asJSON bool) int {
	sockPath, pid := runningSupervisorSocket()
	running := pid > 0
	pidSource := ""
	if pid > 0 {
		pidSource = "control_socket"
	}
	// A broken delegation env (e.g. a GC_SUPERVISOR_SYSTEMD_SCOPE typo) must
	// surface here: status is the first command operators and monitoring run
	// against a delegated supervisor, every mutating lifecycle sibling
	// hard-errors on the same typo, and the service-manager fallback below
	// skips its unit probe when the scope is unparseable — without this
	// diagnostic, the config error reads as a bare "not running".
	_, _, delegationErr := supervisorSystemdDelegation()
	if delegationErr != nil {
		fmt.Fprintf(stderr, "gc supervisor status: warning: %v\n", delegationErr) //nolint:errcheck
	}
	// Fallback liveness when the control socket is unreachable (gascity#2984):
	// a launchd/systemd-managed supervisor may bind its socket at a path the
	// CLI environment does not resolve. Trust the service manager, then the API.
	if !running {
		switch {
		case supervisorServiceManagerActive():
			running, pidSource = true, "service_manager"
		case supervisorAPIReachable():
			running, pidSource = true, "api"
		}
	}
	// Unit ownership only makes sense when we have a real live PID to match
	// against the unit's MainPID and its descendants (ga-9pjtoy) -- the
	// service_manager/api fallback paths above confirm liveness without ever
	// learning a PID.
	var ownership supervisorUnitOwnershipStatus
	if pid > 0 {
		ownership = supervisorDetermineUnitOwnership(pid)
	}
	// A live process is not proof of supervision: on macOS the stop path
	// leaves a persistent launchd override behind, so the supervisor can
	// answer every liveness probe while nothing restarts it after logout.
	// pid is the socket answer start's already-running check reads, so it
	// decides whether the remedy has to stop the supervisor first.
	supervisionWarning := supervisorLaunchdSupervisionWarning(pid > 0)
	if asJSON {
		payload := map[string]any{
			"schema_version": "1",
			"running":        running,
			"pid":            pid,
			"socket_path":    sockPath,
			"checked_paths":  supervisorSocketPathCandidates(),
		}
		if pidSource != "" {
			payload["pid_source"] = pidSource
		}
		if running && pid == 0 {
			// Distinct diagnostic state (gascity#2984): running per service
			// manager / API, but pid discovery via the socket failed.
			payload["socket_status"] = "unreachable"
		}
		if delegationErr != nil {
			payload["config_error"] = delegationErr.Error()
		}
		if pid > 0 {
			payload["supervisor_unit_owned"] = ownership.Status == "owned"
			if ownership.Unit != "" {
				payload["supervisor_unit"] = ownership.Unit
			}
		}
		// api_url is the supervisor API base URL from supervisor.toml — the
		// endpoint the CLI itself dials (supervisorAPIBaseURL) — reported
		// whether or not the supervisor is running. It is absent, with a
		// warning on stderr, when supervisor.toml cannot be read.
		if apiURL, err := supervisorAPIBaseURL(); err != nil {
			fmt.Fprintf(stderr, "gc supervisor status: warning: resolving API URL: %v\n", err) //nolint:errcheck
		} else {
			payload["api_url"] = apiURL
		}
		addSupervisorSupervisionJSON(payload, supervisionWarning)
		if err := writeCLIJSONLine(stdout, payload); err != nil {
			return 1
		}
		return 0
	}
	printSupervisorSupervisionWarning(stderr, supervisionWarning)
	switch {
	case pid > 0:
		fmt.Fprintf(stdout, "Supervisor is running (PID %d)\n", pid) //nolint:errcheck
		switch ownership.Status {
		case "owned":
			fmt.Fprintf(stdout, "Owned by systemd unit %s\n", ownership.Unit) //nolint:errcheck
		case "outside_unit":
			switch {
			case ownership.ProbeErr != nil:
				fmt.Fprintf(stdout, "Warning: could not verify that systemd unit %s owns the supervisor: %v\n", ownership.Unit, ownership.ProbeErr) //nolint:errcheck
			case ownership.UnitActive:
				fmt.Fprintf(stdout, "Warning: running outside systemd unit %s (unit is active but tracking a different process)\n", ownership.Unit) //nolint:errcheck
			default:
				fmt.Fprintf(stdout, "Warning: running outside systemd unit %s (unit is installed but inactive)\n", ownership.Unit) //nolint:errcheck
			}
		}
		return 0
	case running:
		fmt.Fprintf(stdout, "Supervisor is running (pid unavailable: control socket unreachable; liveness confirmed via %s)\n", pidSource) //nolint:errcheck
		return 0
	default:
		fmt.Fprintln(stdout, "Supervisor is not running") //nolint:errcheck
		return 1
	}
}

// addSupervisorSupervisionJSON adds a launchd supervision problem to the
// status payload. The keys are present only when status found one, so
// supervised is never true: its absence means launchd is supervising, the
// host is not macOS, the agent is not installed or its plist cannot be read,
// or launchd could not answer.
func addSupervisorSupervisionJSON(payload map[string]any, warning string) {
	if warning == "" {
		return
	}
	payload["supervised"] = false
	payload["supervision_warning"] = warning
}

// printSupervisorSupervisionWarning reports a launchd supervision problem on
// stderr, leaving the liveness report on stdout and the exit code unchanged.
func printSupervisorSupervisionWarning(stderr io.Writer, warning string) {
	if warning == "" {
		return
	}
	fmt.Fprintf(stderr, "gc supervisor status: warning: %s\n", warning) //nolint:errcheck
}

func newSupervisorReloadCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "reload",
		Short: "Trigger immediate reconciliation of all cities",
		Long: `Send a reload signal to the running supervisor, causing it to
immediately re-read the registry and reconcile all cities. Use this
after killing a child process to force the supervisor to detect the
change and restart it without waiting for the next patrol tick.

The reload also re-reads write_auth_verify_key from supervisor.toml and
swaps the write-auth verifying keys in place, so a key can be enrolled,
rotated, or revoked without a restart. The command prints the key ids
the reload added, removed, or replaced, and exits 1 when the supervisor
refused the new key list and kept the current keys. Other
supervisor.toml settings, read_auth_verify_key included, take effect
only when the supervisor restarts.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if reloadSupervisorReport(stdout, stderr, jsonOut) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL summary")
	return cmd
}

// reloadSupervisor sends a reload command to the running supervisor.
func reloadSupervisor(stdout, stderr io.Writer) int {
	return reloadSupervisorJSON(stdout, stderr, false)
}

func reloadSupervisorJSON(stdout, stderr io.Writer, jsonOut bool) int {
	sockPath, _ := runningSupervisorSocket()
	if sockPath == "" {
		fmt.Fprintln(stderr, "gc supervisor reload: supervisor is not running; start it with 'gc supervisor start'") //nolint:errcheck
		return 1
	}
	conn, err := localsocket.Dial(sockPath, 2*time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "gc supervisor reload: supervisor is not running; start it with 'gc supervisor start'") //nolint:errcheck
		return 1
	}
	defer conn.Close()                                                                //nolint:errcheck
	conn.Write([]byte("reload\n"))                                                    //nolint:errcheck
	conn.SetReadDeadline(time.Now().Add(supervisorReloadWaitTimeout + 5*time.Second)) //nolint:errcheck
	buf := make([]byte, 64)
	n, _ := conn.Read(buf)
	// The bare verb replies with the outcome alone; it carries no write-auth
	// key report.
	switch outcome := supervisorReloadOutcome(strings.TrimSpace(string(buf[:n]))); outcome {
	case supervisorReloadOK, supervisorReloadBusy, supervisorReloadTimeout:
		return writeSupervisorReloadReply(stdout, stderr, jsonOut, supervisorReloadReply{Outcome: outcome})
	}
	fmt.Fprintln(stderr, "gc supervisor reload: supervisor not responding (may be shutting down); try 'gc supervisor start'") //nolint:errcheck
	return 1
}

// managedCity tracks a running CityRuntime inside the supervisor.
type managedCity struct {
	managedCityPlatformState
	cr         *CityRuntime
	name       string // city name at launch — used for name-drift detection
	started    bool
	status     string
	cancel     context.CancelFunc
	done       chan struct{} // closed when the city goroutine exits
	closer     io.Closer     // FileRecorder (or nil); closed on city stop
	tombstoned atomic.Bool   // set before Remove() in shutdown paths for teardown safety
}

// deleteManagedCityIfCurrent prevents a stale city goroutine from removing
// a replacement city that has already been published at the same path.
func deleteManagedCityIfCurrent(cities map[string]*managedCity, path string, current *managedCity) bool {
	if published, ok := cities[path]; ok && published == current {
		delete(cities, path)
		return true
	}
	return false
}

// managedCityStopTimeout returns the grace period for a city stop.
// Only ShutdownTimeoutDuration is used — startup and drift-drain timeouts
// are intentionally excluded because they govern unrelated lifecycle phases.
// The 5s nil-config fallback matches ShutdownTimeoutDuration's own default.
func managedCityStopTimeout(mc *managedCity) time.Duration {
	if mc == nil || mc.cr == nil || mc.cr.cfg == nil {
		return 5 * time.Second
	}
	return mc.cr.cfg.Daemon.ShutdownTimeoutDuration()
}

func managedCityForcedStopTimeout(mc *managedCity) time.Duration {
	timeout := managedCityStopTimeout(mc)
	if timeout <= 0 {
		return timeout
	}
	return timeout * 5
}

// runCityShutdownBounded runs mc.cr.shutdown() in its own goroutine and waits
// for it to finish, bounded by the forced-stop timeout (or mc.done closing
// first). shutdown() is idempotent (guarded by sync.Once), so if it is
// genuinely hung — e.g. on a beads/session call with no context of its own —
// abandoning the goroutine past the bound is safe: it either completes later
// on its own or blocks harmlessly forever without doing further work. This
// keeps a hung shutdown() from blocking the caller's own bounded wait for
// mc.done (#5256).
func runCityShutdownBounded(mc *managedCity) {
	if mc == nil || mc.cr == nil {
		return
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer func() { recover() }() //nolint:errcheck
		defer close(shutdownDone)
		mc.cr.shutdown()
	}()
	select {
	case <-shutdownDone:
	case <-mc.done:
	case <-time.After(managedCityForcedStopTimeout(mc)):
	}
}

// stopManagedCity cancels a city's context, waits up to its configured
// grace period for it to exit, forces shutdown if it doesn't, and then
// closes the bead provider and file recorder. It returns a non-nil error
// when the city did not exit cleanly within the budget. Stderr still
// receives a trace line for operability; the returned error is for
// callers (runSupervisor) that need to aggregate shutdown status.
func stopManagedCity(mc *managedCity, cityPath string, stderr io.Writer) error {
	if mc == nil {
		return nil
	}
	defer func() {
		if mc.closer != nil {
			mc.closer.Close() //nolint:errcheck
		}
	}()
	mc.cancel()
	timeout := managedCityStopTimeout(mc)
	var stopErr error
	if timeout > 0 {
		select {
		case <-mc.done:
			quiesced, err := waitForCityStoreQuiesce(mc, stderr)
			if err != nil {
				stopBeadsProviderAfterQuiesceDrain(mc, cityPath, quiesced)
				return err
			}
			if err := shutdownBeadsProvider(cityPath); err != nil {
				fmt.Fprintf(stderr, "gc supervisor: city '%s': bead store: %v\n", mc.name, err) //nolint:errcheck
			}
			return nil
		case <-time.After(timeout):
			fmt.Fprintf(stderr, "gc supervisor: city '%s' did not exit within %s after cancel; forcing shutdown\n", mc.name, timeout) //nolint:errcheck
			stopErr = fmt.Errorf("city %q did not exit within %s after cancel", mc.name, timeout)
		}
	}
	forceTimeout := managedCityForcedStopTimeout(mc)
	if mc.cr != nil {
		if mc.cr.forceStopShutdown != nil {
			mc.cr.forceStopShutdown.Store(true)
		}
		// forceDeadline bounds the *combined* time spent inside
		// runCityShutdownBounded and the wait below by forceTimeout, not
		// forceTimeout each: runCityShutdownBounded can return early (its
		// shutdownDone fires as soon as mc.cr.shutdown() itself returns,
		// which says nothing about whether mc.done has closed yet), so the
		// remaining wait for mc.done must shrink by however long that
		// already took rather than restart a fresh full-length timeout.
		forceDeadline := time.Now().Add(forceTimeout)
		runCityShutdownBounded(mc)
		if forceTimeout > 0 {
			select {
			case <-mc.done:
				// Forced shutdown completed within its budget — the city
				// is out. Clear the pending error so we report success.
				stopErr = nil
			case <-time.After(time.Until(forceDeadline)):
				fmt.Fprintf(stderr, "gc supervisor: city '%s' did not exit within %s after forced shutdown\n", mc.name, forceTimeout) //nolint:errcheck
				stopErr = fmt.Errorf("city %q did not exit within %s after forced shutdown", mc.name, forceTimeout)
			}
		}
	} else if forceTimeout > 0 {
		select {
		case <-mc.done:
			stopErr = nil
		case <-time.After(forceTimeout):
			fmt.Fprintf(stderr, "gc supervisor: city '%s' did not exit within %s after forced shutdown\n", mc.name, forceTimeout) //nolint:errcheck
			stopErr = fmt.Errorf("city %q did not exit within %s after forced shutdown", mc.name, forceTimeout)
		}
	}
	quiesced, err := waitForCityStoreQuiesce(mc, stderr)
	if err != nil {
		stopBeadsProviderAfterQuiesceDrain(mc, cityPath, quiesced)
		return errors.Join(stopErr, err)
	}
	if err := shutdownBeadsProvider(cityPath); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': bead store: %v\n", mc.name, err) //nolint:errcheck
	}
	return stopErr
}

func stopManagedCityPreservingSessions(mc *managedCity, _ string, stderr io.Writer) error {
	if mc == nil {
		return nil
	}
	if mc.cr != nil {
		mc.cr.preserveSessionsOnShutdown()
	}
	mc.cancel()
	timeout := managedCityStopTimeout(mc)
	var stopErr error
	waitForRuntimeShutdown := timeout <= 0
	if timeout > 0 {
		select {
		case <-mc.done:
		case <-time.After(timeout):
			fmt.Fprintf(stderr, "gc supervisor: city '%s' did not exit within %s after preserve-mode cancel\n", mc.name, timeout) //nolint:errcheck
			stopErr = fmt.Errorf("city %q did not exit within %s after preserve-mode cancel", mc.name, timeout)
			waitForRuntimeShutdown = true
		}
	}
	if waitForRuntimeShutdown && mc.cr != nil {
		forceTimeout := managedCityForcedStopTimeout(mc)
		// forceDeadline bounds the *combined* time spent inside
		// runCityShutdownBounded and the wait below by forceTimeout, not
		// forceTimeout each — see stopManagedCity for the full rationale:
		// runCityShutdownBounded can return early (its shutdownDone fires as
		// soon as mc.cr.shutdown() itself returns, which says nothing about
		// whether mc.done has closed yet), so the remaining wait for mc.done
		// must shrink by however long that already took rather than restart
		// a fresh full-length timeout.
		forceDeadline := time.Now().Add(forceTimeout)
		runCityShutdownBounded(mc)
		if forceTimeout > 0 {
			select {
			case <-mc.done:
				stopErr = nil
			case <-time.After(time.Until(forceDeadline)):
				fmt.Fprintf(stderr, "gc supervisor: city '%s' did not exit within %s after preserve-mode shutdown wait\n", mc.name, forceTimeout) //nolint:errcheck
				stopErr = fmt.Errorf("city %q did not exit within %s after preserve-mode shutdown wait", mc.name, forceTimeout)
			}
		}
	}
	if mc.closer != nil {
		mc.closer.Close() //nolint:errcheck
	}
	return stopErr
}

// notifySdState reports supervisor lifecycle state to a notify-aware
// service manager (systemd Type=notify) via sd_notify. It is a plain
// no-op when NOTIFY_SOCKET is unset; send failures are logged but
// never affect supervisor operation.
func notifySdState(stderr io.Writer, state string) {
	if _, err := sdnotify.Notify(state); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: sd_notify %s: %v\n", state, err) //nolint:errcheck
	}
}

// Go enables heap profiling by default (MemProfileRate = 512 KiB), and
// runtime.mProf_Flush walks the entire mprof bucket list on every GC
// cycle, at the tail of gcMarkTermination. It runs immediately after the
// world restarts, not inside the STW pause -- see the Go 1.26.6 runtime
// (mgc.go): "This is relatively expensive, so we don't do it with the
// world stopped." So the cost is CPU plus delayed post-GC progress on the
// mark-termination path, not GC pause time.
//
// It is still substantial on a long-lived daemon: a 90s profile of a
// 7-day-old supervisor found mProf_Flush was ~23% of all on-CPU time and
// effectively the whole of the gcMarkTermination cost -- building a heap
// profile nothing reads. Zeroing the rate here stops the bucket set
// accumulating across the daemon's long-running phase; buckets created
// during CLI setup are a small fixed set and are still flushed.
//
// gc only serves pprof under GC_PPROF=1 (api.StartPprof), so reuse that
// same gate rather than introducing a second knob.

// configureSupervisorRuntime tunes runtime knobs for the long-lived supervisor
// daemon. See the comment above for why heap profiling is disabled by default.
func configureSupervisorRuntime() {
	if os.Getenv("GC_PPROF") != "1" {
		goruntime.MemProfileRate = 0
	}
}

// attachSupervisorLogTee returns stdout and stderr teed to
// ~/.gc/supervisor.log, and a func that closes the log.
//
// It always tees so `gc supervisor logs` works regardless of how the
// supervisor was invoked. It skips the tee when stdout/stderr already point at
// the same file (manual `gc supervisor start` path) to avoid double-logging,
// and when GC_SUPERVISOR_LOG_TEE=0 opts out entirely so the service manager's
// log (e.g. journald under systemd) is the single sink.
func attachSupervisorLogTee(stdout, stderr io.Writer) (io.Writer, io.Writer, func()) {
	if supervisorLogTeeDisabled() {
		fmt.Fprintf(stderr, "gc supervisor: log tee disabled (%s=0); not writing %s\n", supervisorLogTeeEnv, supervisorLogPath()) //nolint:errcheck
		return stdout, stderr, func() {}
	}
	logFile, err := openSupervisorLogForTee()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: tee disabled: %v\n", err) //nolint:errcheck
		return stdout, stderr, func() {}
	}
	if shouldTeeSupervisorLog(stdout, logFile) {
		stdout = io.MultiWriter(stdout, logFile)
	}
	if shouldTeeSupervisorLog(stderr, logFile) {
		stderr = io.MultiWriter(stderr, logFile)
	}
	return stdout, stderr, func() { logFile.Close() } //nolint:errcheck // best-effort close at exit
}

// runSupervisor is the main supervisor loop. It acquires the lock,
// starts a control socket, reads the registry, starts CityRuntimes,
// and runs until canceled.
func runSupervisor(stdout, stderr io.Writer) int {
	configureSupervisorRuntime()
	markProgramShadowLongLived()

	if pid := supervisorAlive(); pid != 0 {
		fmt.Fprintf(stderr, "gc supervisor: supervisor already running (PID %d)\n", pid) //nolint:errcheck
		return 1
	}

	// Ensure ~/.gc/ exists. doSupervisorStart does this when invoked
	// manually (mkdir + open log file before spawning the child), but the
	// systemd/launchd/container paths jump straight to `gc supervisor run`
	// without that prep — which leaves operators with `gc supervisor logs`
	// reporting "log file not found" and no way to see startup errors.
	if err := os.MkdirAll(supervisor.DefaultHome(), 0o700); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: ensuring home dir %s: %v\n", supervisor.DefaultHome(), err) //nolint:errcheck
		return 1
	}
	// Capture prior-instance evidence before acquireSupervisorLockAndRotateLog
	// (re)creates the lock file: its existence means a supervisor ran
	// on this machine before, which lets the restart-cause derivation
	// distinguish a crashed prior instance from a first start.
	_, lockStatErr := os.Stat(supervisorLockPath())
	priorInstanceRan := lockStatErr == nil

	// Bound supervisor.log before attaching to it. A supervisor that fails
	// the same way on every start crash-loops under its service manager
	// (systemd Restart=always, launchd KeepAlive) and appends identical
	// failure lines through every restart — 645MB in one two-day
	// bind-conflict incident (#3897) — so every start size-gates the log
	// and archives it at the cap, under the single-instance lock so racing
	// starts cannot interleave the compress/truncate sequence. Rotation
	// failures are surfaced but never block startup: a supervisor with an
	// oversized log beats no supervisor.
	lock, err := acquireSupervisorLockAndRotateLog(supervisorLogPath(), time.Now(), stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: %v\n", err) //nolint:errcheck
		return 1
	}
	defer lock.Close() //nolint:errcheck
	stdout, stderr, closeLogTee := attachSupervisorLogTee(stdout, stderr)
	defer closeLogTee() // keep after later run-loop cleanup defers

	// A service manager can launch this command without gc start, so it needs
	// its own refusal, after the tee so the reason reaches supervisor.log.
	if err := checkSymlinksOrSafeGit("supervisor", symlinkProbe, junctionGitCheck, stderr); err != nil {
		return 1
	}

	// Holding the instance lock, consume the clean-shutdown handoff
	// token the previous instance's STOPPING path left behind (if any)
	// and classify how that instance exited.
	previousExit, previousExitDetail := supervisor.ConsumePreviousExit(supervisor.DefaultHome(), priorInstanceRan)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shutdownCtl := newSupervisorShutdownController()
	// Track managed cities via atomic-snapshot registry. API reads are
	// lock-free (atomic pointer load); mutations go through citiesMu.
	registry := newCityRegistry()
	if supFR, supErr := openSupervisorEventsRecorder(supervisor.RuntimeDir(), stderr); supErr == nil {
		registry.SetSupervisorRecorder(supFR)
		defer supFR.Close() //nolint:errcheck
	}
	emitSupervisorStarted(stderr, registry.SupervisorEventRecorder(), previousExit, previousExitDetail)
	requestShutdown := func(mode supervisorShutdownMode, trigger shutdownTrigger) bool {
		return requestSupervisorShutdown(stderr, registry.SupervisorEventRecorder(), shutdownCtl, cancel, mode, trigger)
	}

	// Reconcile channel — triggers immediate reconciliation from the reload
	// signal, where the platform has one, or the "reload" endpoint command.
	reconcileCh := make(chan reconcileRequest, 1)

	// Signal handler: SIGINT/SIGTERM → shutdown, SIGHUP → immediate reconcile
	// where the platform delivers it. supervisorControlSignals owns that set;
	// the loop below stays platform-neutral because a signal it never receives
	// costs nothing.
	sigCh := make(chan os.Signal, 2)
	supervisorSignalNotify(sigCh, supervisorControlSignals()...)
	defer signal.Stop(sigCh)
	if hint := supervisorReloadSignalHint(); hint != "" {
		fmt.Fprintln(stderr, hint) //nolint:errcheck
	}
	shutdownSignalsDone := make(chan struct{})
	defer close(shutdownSignalsDone)
	go supervisorSignalLoop(sigCh, shutdownSignalsDone, requestShutdown, func() {
		fmt.Fprintln(stderr, "SIGHUP received, triggering reconciliation...") //nolint:errcheck
		select {
		case reconcileCh <- reconcileRequest{}:
		default: // reconcile already pending
		}
	}, stderr)

	// Load supervisor config.
	supCfg, err := supervisorLoadConfig(supervisor.ConfigPath())
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: config: %v\n", err) //nolint:errcheck
		return 1
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := cleanupSupervisorWorkspaceServicesForSupervisorStart(supervisor.DefaultHome()); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: workspace-service startup cleanup: %v\n", err) //nolint:errcheck
		return 1
	}

	// Start API server with city-namespaced routing (Phase 2).
	startedAt := time.Now()
	bind := supCfg.Supervisor.BindOrDefault()
	port := supCfg.Supervisor.PortOrDefault()
	nonLocal := bind != "127.0.0.1" && bind != "localhost" && bind != "::1"
	readOnly := nonLocal && !supCfg.Supervisor.AllowMutations
	if readOnly {
		fmt.Fprintf(stderr, "gc supervisor: binding to %s — mutation endpoints disabled (non-localhost)\n", bind) //nolint:errcheck
	}
	cityInitSvc, err := newCityInitService()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: %v\n", err) //nolint:errcheck
		return 1
	}
	apiMux := api.NewSupervisorMux(registry, cityInitSvc, readOnly, version, commit, startedAt)
	if len(supCfg.Supervisor.AllowedOrigins) > 0 {
		apiMux.WithAllowedOrigins(supCfg.Supervisor.AllowedOrigins)
	}
	if len(supCfg.Supervisor.AllowedHosts) > 0 {
		apiMux.WithAllowedHosts(supCfg.Supervisor.AllowedHosts)
	}
	// Gate city-config mutations on a signed write grant when configured. Fail
	// closed at boot if write-auth is required but no key is set, or if a
	// non-loopback + allow_mutations bind has no key and no ack knob (G10), so the
	// multi-city supervisor cannot silently serve mutations unguarded.
	if err := api.InstallWriteAuth(apiMux, supCfg.Supervisor.WriteAuthVerifyKey, supCfg.Supervisor.WriteAuthRequired, api.WriteAuthBindContext{
		NonLocal:        nonLocal,
		AllowMutations:  supCfg.Supervisor.AllowMutations,
		AllowUnverified: supCfg.Supervisor.WriteAuthAllowUnverified,
	}); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: write-auth: %v\n", err) //nolint:errcheck
		return 1
	}
	// Gate city reads on a signed read grant when configured. Fail closed at boot
	// if read-auth is required but no key is set, so the supervisor cannot
	// silently serve reads unguarded.
	if err := api.InstallReadAuth(apiMux, supCfg.Supervisor.ReadAuthVerifyKey, supCfg.Supervisor.ReadAuthRequired); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: read-auth: %v\n", err) //nolint:errcheck
		return 1
	}
	// G23: a hardened supervisor bind (non-loopback + allow_mutations) previously
	// booted silent. Emit the loud unauthenticated-read-plane warning (shared with
	// the standalone controller seam) so an operator sees the read surface needs a
	// network front. grantGated and readAuthInstalled are resolved the same way
	// InstallWriteAuth/InstallReadAuth did; a read-auth verifier suppresses the
	// warning because the read plane is then authenticated.
	if nonLocal && supCfg.Supervisor.AllowMutations {
		grantGated := false
		if v, verr := api.ResolveWriteAuthVerifier(supCfg.Supervisor.WriteAuthVerifyKey, supCfg.Supervisor.WriteAuthRequired); verr == nil && v != nil {
			grantGated = true
		}
		readAuthInstalled := false
		if v, verr := api.ResolveReadAuthVerifier(supCfg.Supervisor.ReadAuthVerifyKey, supCfg.Supervisor.ReadAuthRequired); verr == nil && v != nil {
			readAuthInstalled = true
		}
		warnUnauthenticatedReadPlane(stderr, bind, grantGated, readAuthInstalled)
	}

	// Host the embedded dashboard SPA + host-side /api plane on the same
	// listener (same-origin), so the supervisor serves the dashboard for all
	// registered cities. Disabled with GC_SUPERVISOR_DASHBOARD=0.
	dashboardPlane, dashErr := attachDashboard(apiMux, registry, readOnly, bind, port)
	if dashErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: dashboard: %v\n", dashErr) //nolint:errcheck
		return 1
	}
	dashboardMounted := dashboardPlane != nil
	if dashboardPlane == nil {
		// The typed run census is available even when the embedded dashboard is
		// disabled. Keep its incremental plane unmounted in that posture.
		dashboardPlane = newRunCensusPlane(apiMux, registry)
	}
	dashboardPlane.Start(ctx)
	defer dashboardPlane.Stop()

	pprofSrv, pprofErr := api.StartPprof("")
	if pprofErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: pprof: %v\n", pprofErr) //nolint:errcheck
	}
	if pprofSrv != nil {
		defer func() {
			shutCtx, c := context.WithTimeout(context.Background(), 2*time.Second)
			defer c()
			pprofSrv.Shutdown(shutCtx) //nolint:errcheck
		}()
	}

	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	apiLis, apiErr := net.Listen("tcp", addr)
	if apiErr != nil {
		if supervisorAddrInUse(apiErr) && supervisorRespondingGCSupervisor(addr) {
			fmt.Fprint(stderr, supervisorPortInUseMessage(addr, supervisor.ConfigPath())) //nolint:errcheck
			return supervisorExitCodePortInUse
		}
		fmt.Fprintf(stderr, "gc supervisor: api: listen %s failed: %v\n", addr, apiErr) //nolint:errcheck
		return 1
	}
	if port >= supervisorEphemeralPortWarningThreshold {
		_, _ = fmt.Fprintf(stderr,
			"gc supervisor: WARNING: API binding to ephemeral port %d -- "+
				"set port = 8372 in ~/.gc/supervisor.toml\n", port)
	}
	go func() {
		if err := apiMux.Serve(apiLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "gc supervisor: api: %v\n", err) //nolint:errcheck
		}
	}()
	defer func() {
		shutCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		apiMux.Shutdown(shutCtx) //nolint:errcheck
	}()
	fmt.Fprintf(stdout, "Supervisor API listening on http://%s\n", addr) //nolint:errcheck
	writeSupervisorDashboardStartup(stdout, dashboardMounted, readOnly, bind, port)

	// External event forwarders consume the typed supervisor stream without
	// configuring [events.export]. Allow that long-lived supervisor unit to arm
	// the same transcript correlation sidecars independently.
	armSupervisorTranscriptMetaFromEnv(stderr)

	// Redacted event export (opt-in via [events.export]). No-op unless an
	// endpoint is configured.
	if supCfg.Events.Export.Enabled() {
		// The returned drain handle is intentionally discarded: the supervisor's
		// home dir outlives the process, so there is nothing to wait for before
		// teardown. Tests that own a transient home (t.TempDir) Wait on it.
		_ = startEventExport(ctx, supCfg.Events.Export, apiMux.EventProviders, supervisor.DefaultHome(), stderr)
	}

	// Control socket — uses supervisor-specific path, not the per-city controller socket.
	sockPath := supervisorSocketPath()
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: creating socket dir: %v\n", err) //nolint:errcheck
		return 1
	}
	shut := newShutdownState()
	lis, err := startSupervisorSocket(sockPath, requestShutdown, reconcileCh, shut)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: %v\n", err) //nolint:errcheck
		return 1
	}
	// Socket teardown order matters. Defers run in LIFO, so listed last =
	// executes first. We want:
	//   1. Signal shutdown completion (shut.finish) so blocked "stop"
	//      handlers can write their done:* line.
	//   2. Brief pause (0.5s) so those writes reach the client before the
	//      socket closes.
	//   3. Close listener + remove socket path.
	// The ctx.Done() branch below calls shut.finish directly before it
	// returns; this defer is the safety net for any other return path
	// (early errors, panics) so socket handlers never block forever.
	defer func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	}()
	defer func() {
		select {
		case <-shut.done:
		default:
			shut.finish(fmt.Errorf("supervisor exited before shutdown aggregation"))
		}
		// Give in-flight "stop" handlers a short window to emit their
		// done:* line before the listener closes.
		time.Sleep(500 * time.Millisecond)
	}()

	fmt.Fprintln(stdout, "Supervisor started.") //nolint:errcheck

	// Tell a notify-aware service manager (systemd Type=notify) that
	// startup is complete: flock held, control socket and API serving.
	notifySdState(stderr, sdnotify.Ready)

	// Reconciliation loop.
	interval := supCfg.Supervisor.PatrolIntervalDuration()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// safeReconcile wraps reconcileCities with panic recovery so a bug
	// in the reconciliation loop doesn't crash the entire supervisor.
	safeReconcile := func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(stderr, "gc supervisor: reconcile panicked: %v\n", r) //nolint:errcheck
			}
		}()
		reconcileCities(ctx, reg, registry, supCfg.Publication, stdout, stderr)
		// Pet the service-manager watchdog (WatchdogSec=) only after a
		// reconcile cycle completes; a panic above skips this, so a
		// wedged reconcile loop surfaces as a watchdog timeout even
		// while the API stays responsive.
		notifySdState(stderr, sdnotify.Watchdog)
	}

	// Initial reconcile.
	safeReconcile()

	for {
		select {
		case <-ticker.C:
			safeReconcile()
		case req := <-reconcileCh:
			// Reload-triggered reconcile (SIGHUP or the "reload" socket
			// command): bracket it with RELOADING=1/READY=1 so a
			// notify-aware service manager sees the reload lifecycle.
			// Ticker and initial reconciles are not reloads and must
			// not emit RELOADING.
			notifySdState(stderr, sdnotify.Reloading)
			// Rotate write-auth verifying keys from the current
			// supervisor.toml and hand the outcome to a reporting client
			// before reconciling. Only the key set changes; cities and their
			// sessions are untouched.
			req.reportWriteAuthKeys(reloadSupervisorWriteAuthKeys(apiMux, stderr))
			safeReconcile()
			// Also poke all running cities so they immediately reconcile
			// their agents (e.g. after a child process was killed).
			snap := registry.Snapshot()
			for _, v := range snap.all {
				if !v.Started || v.cs == nil {
					continue
				}
				// A view's state is always its runtime's *controllerState.
				cs, ok := v.cs.(*controllerState)
				if !ok || cs == nil {
					fmt.Fprintf(stderr, "gc supervisor: reload: city '%s': state %T has no controller wake; not poked\n", v.Name, v.cs) //nolint:errcheck // best-effort stderr
					continue
				}
				cs.wakeOf().Enqueue(wakeReasonSupervisor, reconcilekey.Allocator()) // reload: re-plan each city
			}
			// Per sd_notify(3) a reload ends with READY=1.
			notifySdState(stderr, sdnotify.Ready)
			if req.done != nil {
				close(req.done)
			}
		case <-ctx.Done():
			notifySdState(stderr, sdnotify.Stopping)
			// Shutdown all cities. Collect under lock, then stop outside
			// to avoid blocking API requests during graceful shutdown.
			var toStop map[string]*managedCity
			registry.BatchUpdate(func(
				cities map[string]*managedCity,
				_ map[string]cityInitProgress,
				_ map[string]*initFailRecord,
				_ map[string]*panicRecord,
			) {
				toStop = make(map[string]*managedCity, len(cities))
				for k, v := range cities {
					v.tombstoned.Store(true)
					toStop[k] = v
					delete(cities, k)
				}
			})
			preserveSessions := shutdownCtl.preservesSessionsAfterSettle(supervisorShutdownSettleDelay)
			var stopFailures []string
			for name, mc := range toStop {
				if preserveSessions {
					fmt.Fprintf(stdout, "Preserving city '%s' sessions for re-adoption...\n", name) //nolint:errcheck
				} else {
					fmt.Fprintf(stdout, "Stopping city '%s'...\n", name) //nolint:errcheck
				}
				stopFn := stopManagedCity
				if preserveSessions {
					stopFn = stopManagedCityPreservingSessions
				}
				if err := stopFn(mc, name, stderr); err != nil {
					stopFailures = append(stopFailures, fmt.Sprintf("%s: %s", name, err.Error()))
					fmt.Fprintf(stdout, "City '%s' stop reported error (see stderr).\n", name) //nolint:errcheck
				} else {
					if preserveSessions {
						fmt.Fprintf(stdout, "City '%s' preserved.\n", name) //nolint:errcheck
					} else {
						fmt.Fprintf(stdout, "City '%s' stopped.\n", name) //nolint:errcheck
					}
				}
			}
			var shutErr error
			if len(stopFailures) > 0 {
				shutErr = fmt.Errorf("%d cities did not shut down cleanly: %s", len(stopFailures), strings.Join(stopFailures, "; "))
				fmt.Fprintf(stderr, "gc supervisor: %v\n", shutErr) //nolint:errcheck
			}
			shut.finish(shutErr)
			// STOPPING path complete — leave the clean-shutdown handoff
			// token for the next instance's restart-cause derivation.
			if err := supervisor.WriteShutdownMarker(supervisor.DefaultHome()); err != nil {
				fmt.Fprintf(stderr, "gc supervisor: %v\n", err) //nolint:errcheck
			}
			fmt.Fprintln(stdout, "Supervisor stopped.") //nolint:errcheck
			return supervisorShutdownExitCode(shutErr)
		}
	}
}

// panicRecord tracks consecutive panic count and next-eligible-restart time
// for crash-loop backoff on consistently-failing cities.
type panicRecord struct {
	count   int
	backoff time.Time // don't restart until after this time
}

// initFailRecord tracks consecutive initialization failure count and
// backoff for cities that fail prepareCityForSupervisor or config load.
// The configMod field lets us reset backoff when the user fixes their config.
type initFailRecord struct {
	count      int
	backoff    time.Time
	configMod  time.Time // mtime of city.toml at last failure
	lastError  string    // last error message for user-facing feedback
	dirAbsent  int       // consecutive failures where the city directory is gone
	configFail int       // consecutive failures where city.toml itself fails to load
	// bd is the city's bd binary (cityBDBinary) at the last failure. A
	// changed bd (a `brew upgrade beads`, a downgrade, a replaced pinned
	// binary, or bd appearing or disappearing) clears any backoff,
	// structural included: the failure may have been bd's.
	bd supervisorBDState
}

// supervisorBDRead is how the supervisor's look at a city's bd ended.
type supervisorBDRead int

const (
	// supervisorBDUnrecorded is a record no bd was looked at for; it never
	// counts as a change.
	supervisorBDUnrecorded supervisorBDRead = iota
	// supervisorBDFound is a bd found and identified.
	supervisorBDFound
	// supervisorBDMissing is no bd found (not on PATH, or the pin is gone).
	supervisorBDMissing
	// supervisorBDUnreadable is a bd found but not identified.
	supervisorBDUnreadable
)

// supervisorBDState is the city's bd binary as the init backoff sees it:
// bdBinaryID (bdVersionFingerprint) when it was identified, else only how
// the look ended and the path found. Error text is never part of it, so a bd
// that stays missing or unreadable is the same state on every look and
// never resets the backoff.
type supervisorBDState struct {
	read supervisorBDRead
	path string     // the bd found; empty when missing
	id   bdBinaryID // set when read == supervisorBDFound
}

// supervisorBDFingerprint identifies the bd binary a city runs
// (cityBDBinary) for the init backoff, through currentBDBinaryFingerprint.
func supervisorBDFingerprint(cityPath string) supervisorBDState {
	path, id, err := currentBDBinaryFingerprint(cityBDBinary(cityPath))
	switch {
	case errors.Is(err, errBDNotFound):
		return supervisorBDState{read: supervisorBDMissing}
	case err != nil:
		return supervisorBDState{read: supervisorBDUnreadable, path: path}
	}
	return supervisorBDState{read: supervisorBDFound, path: path, id: id}
}

// initFailureBDChanged reports whether the city's bd binary differs from the
// one recorded at its last init failure. An unrecorded state is not a change.
func initFailureBDChanged(cityPath string, recorded supervisorBDState) bool {
	if recorded.read == supervisorBDUnrecorded {
		return false
	}
	return supervisorBDFingerprint(cityPath) != recorded
}

const staleCityDirAbsentThreshold = 3

// staleCityConfigLoadFailThreshold mirrors staleCityDirAbsentThreshold: a
// city whose city.toml fails to load for this many consecutive reconcile
// attempts is exactly as dead as one whose directory has vanished, and its
// registration should be dropped rather than retried under a capped
// backoff forever (#5313).
const staleCityConfigLoadFailThreshold = staleCityDirAbsentThreshold

// structuralInitFailureBackoff is the retry interval for init failures
// classified as structural (see isStructuralInitFailureMessage) -- far
// longer than the transient-failure ceiling, since retrying sooner cannot
// help: the failure requires an out-of-band fix no in-city action can
// trigger (#4484).
const structuralInitFailureBackoff = time.Hour

// migrationPendingRetryInterval is how often the supervisor re-checks a city
// whose init bd refused for a database that waits for an operator: a pending
// migration (initFailureMigrationPending) or a database ahead of the city's
// bd (initFailureStoreAhead). It is short because the fix is an operator
// action outside the city that gc cannot observe, so the city starts about a
// minute after the last database is migrated instead of an hour later
// (#9890, #9897, #10461).
const migrationPendingRetryInterval = 60 * time.Second

// initFailureClass is how the supervisor retries a failed city init.
type initFailureClass int

const (
	// initFailureTransient retries with capped exponential backoff.
	initFailureTransient initFailureClass = iota
	// initFailureStructural waits structuralInitFailureBackoff.
	initFailureStructural
	// initFailureMigrationPending is bd refusing a database until an operator
	// migrates it (isMigrationPendingRefusal). gc never migrates, and cannot
	// see the operator do it, so it re-checks every
	// migrationPendingRetryInterval.
	initFailureMigrationPending
	// initFailureStoreAhead is a database already migrated past the schema
	// the city's bd knows, to one the beads series gc links knows
	// (isStoreAheadRefusal). Installing or pinning a bd of that series fixes
	// it, which a changed bd binary notices at once; until then it re-checks
	// every migrationPendingRetryInterval, never the structural hour.
	initFailureStoreAhead
)

// classifyInitFailureMessage classifies an init failure message. Mirrors
// runtime.IsSessionGone's message-substring classification style for
// external-subprocess errors with no typed sentinel available: the
// supervisor classifies the message it records, and re-classifies it later.
func classifyInitFailureMessage(msg string) initFailureClass {
	switch {
	case isBDOutOfRangeMessage(msg):
		// An out-of-range bd (supervisorCheckBDRange): only installing or
		// pinning another bd (or GC_BD_VERSION_GUARD=warn) fixes it, and a
		// changed bd binary clears the backoff at once.
		return initFailureStructural
	case isMigrationPendingRefusal(msg):
		return initFailureMigrationPending
	case isStoreAheadRefusal(msg):
		return initFailureStoreAhead
	case strings.Contains(msg, "schema version mismatch"):
		// Any other bd schema-version gate: a database past the schema of
		// the beads library linked into gc, an older skew (#4484), or one
		// whose server owns its schema.
		return initFailureStructural
	}
	return initFailureTransient
}

// isMigrationPendingRefusal reports whether msg carries bd's refusal of a
// database that waits for an operator's migration, one bd applies only with
// explicit consent. bd 1.4 and bd 1.5 word it the same way
// (bdSchemaRefusalMarkers): the read refusal "schema version mismatch:
// database is at v66, binary expects v75; bd does not migrate a database
// without explicit consent — …", the consent gate's "… bd no longer migrates
// a database without explicit consent" and "bd no longer upgrades a database
// automatically", and the remote-migrate gate's refusal to auto-apply a
// migration to a shared server or a remote-backed database, whose body quotes
// "schema version mismatch" too. The operator answers each with
// `bd migrate schema` (with --force where bd names it). A database whose
// server owns its schema is not pending here: only that server's operator
// migrates it. Neither is a remote-migrate gate stop (adopt, pull first,
// forked schema), which no migration answers.
func isMigrationPendingRefusal(msg string) bool {
	switch kind, _ := classifyBdSchemaOutput(msg); kind {
	case bdRefusalMigrate, bdRefusalShared, bdRefusalRemote:
		return true
	}
	return false
}

// bdSchemaAheadRE matches bd's refusal of a database ahead of it, worded the
// same by bd 1.4 and bd 1.5 (beads internal/storage/schema SchemaSkewError):
// "schema version mismatch: database is at v75, binary knows up to v74 (1
// migration ahead)".
var bdSchemaAheadRE = regexp.MustCompile(`schema version mismatch: database is at v(\d+), binary knows up to v(\d+)`)

// isStoreAheadRefusal reports whether msg is bd refusing a database that a bd
// of the beads series gc links has already migrated past the schema the
// city's own bd knows: a bd 1.4 over a database bd 1.5 migrated to v75, as gc
// 1.5.x re-checked a bd 1.3 over a database bd 1.4 migrated (#9897).
// Installing or pinning a bd of that series fixes it. A database past the
// linked library's schema, and an older skew below the linked series
// (#4484's v53 against a bd that knows up to v49), are not this case.
func isStoreAheadRefusal(msg string) bool {
	_, ok := storeAheadSchema(msg)
	return ok
}

// storeAheadSchema is the schema of the database in a store-ahead refusal
// (isStoreAheadRefusal), the one a bd must know to open it.
func storeAheadSchema(msg string) (int, bool) {
	m := bdSchemaAheadRE.FindStringSubmatch(msg)
	if m == nil {
		return 0, false
	}
	database, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	knows, err := strconv.Atoi(m[2])
	if err != nil {
		return 0, false
	}
	linked, _ := beads.PinnedSchemaCursors()
	if knows >= database || database < beads.SchemaCursorSeriesFloor || database > linked {
		return 0, false
	}
	return database, true
}

// isStructuralInitFailureMessage reports whether msg indicates an init
// failure that no amount of retrying -- or editing city.toml -- can ever
// resolve: a bd schema-version gate that needs an out-of-band fix (a
// database past the linked library's schema, #4484's older skew, a schema a
// gateway server owns), or an out-of-range bd (supervisorCheckBDRange),
// which only installing or pinning another bd (or GC_BD_VERSION_GUARD=warn)
// fixes. A pending migration the operator runs (isMigrationPendingRefusal)
// and a database ahead of the city's bd that a bd of the linked series
// opens (isStoreAheadRefusal) are not structural.
func isStructuralInitFailureMessage(msg string) bool {
	return classifyInitFailureMessage(msg) == initFailureStructural
}

// initFailureBackoffDelay computes the retry backoff for the count-th
// consecutive init failure. Transient failures use capped exponential
// backoff (10s doubling to a 5-minute ceiling, unchanged from before
// #4484); structural failures (see isStructuralInitFailureMessage) back
// off to structuralInitFailureBackoff immediately, since the standard
// escalation cannot help a failure retrying will never resolve. A database
// that waits for an operator re-checks every migrationPendingRetryInterval.
func initFailureBackoffDelay(count int, msg string) time.Duration {
	switch classifyInitFailureMessage(msg) {
	case initFailureStructural:
		return structuralInitFailureBackoff
	case initFailureMigrationPending, initFailureStoreAhead:
		return migrationPendingRetryInterval
	}
	exp := count - 1
	if exp > 5 {
		exp = 5
	}
	delay := time.Duration(10<<exp) * time.Second
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	return delay
}

// supervisorBootStepReportThreshold is how long a named boot step has to take
// before it is worth a line in the supervisor log. Every step of a city start
// that can plausibly exceed it runs under a phase name, so a slow boot is
// attributable from the log alone rather than appearing as an unnamed gap
// between two phases (ga-1e78j).
const supervisorBootStepReportThreshold = time.Second

// supervisorBootStepNow is the clock the boot-phase timer reads. It is a
// variable so tests can prove the phase wiring without sleeping through the
// threshold; production never replaces it.
var supervisorBootStepNow = time.Now

// reconcileCities compares the registry against running cities and
// starts/stops as needed. All state access goes through the cityRegistry.
//
// ctx is the supervisor's shutdown signal. It gates only the START fan-out:
// cities already booting are left to finish, and cities not yet submitted are
// dropped and have their queued markers released so the next supervisor run
// selects them again.
func reconcileCities(
	ctx context.Context,
	reg *supervisor.Registry,
	cr *cityRegistry,
	publication supervisor.PublicationConfig,
	stdout, stderr io.Writer,
) {
	entries, err := reg.List()
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: registry: %v\n", err) //nolint:errcheck
		return
	}

	// Build desired set.
	desired := make(map[string]supervisor.CityEntry, len(entries))
	for _, e := range entries {
		desired[e.Path] = e
	}

	// Stop cities no longer in registry. Collect under lock, stop outside
	// to avoid blocking API requests during graceful shutdown.
	var toStop []*managedCity
	var toStopPaths []string
	cr.BatchUpdate(func(
		cities map[string]*managedCity,
		_ map[string]cityInitProgress,
		_ map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		for path, mc := range cities {
			if _, ok := desired[path]; !ok {
				mc.tombstoned.Store(true)
				toStop = append(toStop, mc)
				toStopPaths = append(toStopPaths, path)
				delete(cities, path)
			}
		}
	})

	for i, mc := range toStop {
		path := toStopPaths[i]
		cityName := mc.name
		if cityName == "" {
			cityName = filepath.Base(path)
		}
		fmt.Fprintf(stdout, "Unregistered city '%s', stopping...\n", cityName) //nolint:errcheck
		stopErr := stopManagedCity(mc, path, stderr)
		// Clear backoff so re-registering starts immediately.
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			_ map[string]cityInitProgress,
			initFailures map[string]*initFailRecord,
			panicHistory map[string]*panicRecord,
		) {
			delete(panicHistory, path)
			delete(initFailures, path)
		})
		// Emit the terminal unregister event to the city's event log
		// so /v0/events/stream subscribers observe completion without
		// polling. The event lands on disk BEFORE the running-city
		// provider is dropped from the multiplexer, so connected
		// subscribers see the event via the running-provider path.
		// Best-effort: a failure to open the recorder just means
		// subscribers learn via GET /v0/cities instead.
		reqID, hasReqID, consumeErr := cr.ConsumePendingRequestID(path)
		if consumeErr != nil {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': consume pending request_id for city.unregister completion event failed (path=%s): %v\n", cityName, path, consumeErr) //nolint:errcheck
		}
		if !hasReqID {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': no pending request_id for city.unregister completion event (path=%s)\n", cityName, path) //nolint:errcheck
		}
		if supRec := cr.SupervisorEventRecorder(); supRec != nil && hasReqID {
			emitCityUnregisterTerminalEvent(supRec, reqID, cityName, path, stopErr)
			if stopErr == nil {
				fmt.Fprintf(stdout, "City '%s' stopped.\n", cityName) //nolint:errcheck
			}
		} else if stopErr == nil {
			fmt.Fprintf(stdout, "City '%s' stopped.\n", cityName) //nolint:errcheck
		}
	}

	// Clear panicHistory and initFailures for any path no longer in the
	// desired set. This handles the case where a city panicked or failed
	// init (self-removed from cities + recorded backoff) and was then
	// unregistered — without this, re-registering the fixed city would
	// inherit the old backoff.
	cr.BatchUpdate(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		panicHistory map[string]*panicRecord,
	) {
		for path := range panicHistory {
			if _, ok := desired[path]; !ok {
				delete(panicHistory, path)
			}
		}
		for path := range initFailures {
			if _, ok := desired[path]; !ok {
				delete(initFailures, path)
			}
		}
	})

	// Detect name drift: if a running city's registry name changed,
	// schedule a stop/restart so live routing matches registry identity.
	var nameDriftPaths []string
	var nameDriftCities []*managedCity
	cr.BatchUpdate(func(
		cities map[string]*managedCity,
		_ map[string]cityInitProgress,
		_ map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		for path, mc := range cities {
			if entry, ok := desired[path]; ok {
				if entry.EffectiveName() != mc.name {
					nameDriftPaths = append(nameDriftPaths, path)
					nameDriftCities = append(nameDriftCities, mc)
					delete(cities, path)
				}
			}
		}
	})
	for i, mc := range nameDriftCities {
		fmt.Fprintf(stdout, "City name changed at '%s', restarting...\n", nameDriftPaths[i]) //nolint:errcheck
		_ = stopManagedCity(mc, nameDriftPaths[i], stderr)
	}

	// Start new cities (and name-drifted restarts). Selection marks each
	// candidate queued under the same lock, so the workers below can run
	// outside it without a second pass re-entering a city that is already
	// starting.
	toStart := selectCitiesToStart(cr, desired, supervisorBootPriority())
	skipped := startCityWorkers(ctx, toStart, supervisorBootConcurrency(), stderr, func(entry supervisor.CityEntry) {
		startOneCity(entry, reg, cr, publication, stdout, stderr)
	})
	// A city dropped for shutdown never ran, so it never cleared the marker
	// selectCitiesToStart gave it. Releasing it here is what lets the next
	// supervisor run pick the city up instead of inheriting a stale entry.
	for _, entry := range skipped {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': not started, supervisor is shutting down\n", entry.EffectiveName()) //nolint:errcheck
		releaseQueuedCityStart(cr, entry.Path)
	}
}

// startOneCity brings up one registered city: config load, city preparation,
// session provider, runtime, controller state, boot sweeps, pool hooks, and the
// goroutine that runs it. It is called from a bounded worker pool, so every
// piece of state it touches is either iteration-local or reached through the
// registry's own lock.
//
// The city's initStatus entry is already present when this is called — set to
// [cityInitStatusQueued] by selectCitiesToStart. Ordinary exits clear it as part
// of what they do: the failure branches through recordInitFailure, the success
// branch through publishManagedCity. Those cover every exit this function takes
// deliberately, and none of them covers a PANIC, which is why the deferred
// release below is unconditional rather than a tidy-up for the early returns. A
// leaked entry wedges the city out of the reconcile loop for the life of the
// process, with no backoff and no retry.
func startOneCity(
	entry supervisor.CityEntry,
	reg *supervisor.Registry,
	cr *cityRegistry,
	publication supervisor.PublicationConfig,
	stdout, stderr io.Writer,
) {
	path := entry.Path
	name := entry.EffectiveName()

	// Release this city's initStatus entry however this attempt ends. The three
	// branches below that return before the config load — crash-loop backoff, an
	// absent directory, an init backoff that has not elapsed — record no failure,
	// so nothing else would clear it; and a PANIC anywhere further down skips
	// recordInitFailure and publishManagedCity alike. selectCitiesToStart skips
	// any path holding an entry, and it does so BEFORE it consults either
	// backoff, so whatever is left behind here is not a stale row in a map: it is
	// a city that is never started again. On the ordinary exits the entry is
	// already gone and this is a no-op.
	defer releaseQueuedCityStart(cr, path)

	// Crash-loop backoff: skip cities that panicked recently.
	skipBackoff := func() bool {
		var skip bool
		cr.ReadCallback(func(
			_ map[string]*managedCity,
			_ map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			panicHistory map[string]*panicRecord,
		) {
			pr := panicHistory[path]
			skip = pr != nil && time.Now().Before(pr.backoff)
		})
		return skip
	}()
	if skipBackoff {
		return
	}

	// Auto-unregister cities whose directory no longer exists. If the
	// directory has been absent for staleCityDirAbsentThreshold
	// consecutive reconciliation cycles, remove the registration so
	// the supervisor stops retrying. This catches leftover registrations
	// from test runs or tutorials where the directory was cleaned up
	// but the city was never unregistered.
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		var absentCount int
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			_ map[string]cityInitProgress,
			initFailures map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			ifrec := initFailures[path]
			if ifrec == nil {
				ifrec = &initFailRecord{}
				initFailures[path] = ifrec
			}
			ifrec.dirAbsent++
			absentCount = ifrec.dirAbsent
		})
		if absentCount >= staleCityDirAbsentThreshold {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': directory %s absent for %d cycles, auto-unregistering\n", name, path, absentCount) //nolint:errcheck
			if unregErr := reg.Unregister(path); unregErr != nil {
				fmt.Fprintf(stderr, "gc supervisor: city '%s': auto-unregister failed: %v\n", name, unregErr) //nolint:errcheck
			}
			cr.BatchUpdate(func(
				_ map[string]*managedCity,
				_ map[string]cityInitProgress,
				initFailures map[string]*initFailRecord,
				_ map[string]*panicRecord,
			) {
				delete(initFailures, path)
			})
		}
		return
	}

	// Init failure backoff: skip cities whose init failed recently,
	// unless the config file has been modified (user may have fixed it).
	tomlPath := filepath.Join(path, "city.toml")
	var skipInit bool
	var ifr *initFailRecord
	// retriedFailure is the failure whose backoff a config or bd change cut
	// short. The retry's own failure is logged as a new class only when its
	// class differs from that one's.
	retriedFailure := ""
	cr.ReadCallback(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		rec := initFailures[path]
		if rec != nil && time.Now().Before(rec.backoff) {
			skipInit = true
			cp := *rec
			ifr = &cp
		}
	})
	if skipInit {
		// Check if config was modified since last failure.
		configChanged := false
		if info, err := os.Stat(tomlPath); err == nil && info.ModTime().After(ifr.configMod) {
			configChanged = true
		}
		// A changed bd binary may have been the failure, or its fix (a bd
		// upgrade past a schema gate, a repaired pin), so the city retries
		// now, whatever the failure's class.
		bdChanged := !configChanged && initFailureBDChanged(path, ifr.bd)
		if !configChanged && !bdChanged {
			return
		}
		if bdChanged {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': bd binary changed since the last init failure; retrying now\n", name) //nolint:errcheck
		}
		retriedFailure = ifr.lastError
		// Config or bd changed — reset backoff and retry.
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			_ map[string]cityInitProgress,
			initFailures map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(initFailures, path)
		})
	}

	// recordInitFailure logs the error, ends the attempt, and records
	// backoff state.
	//
	// Clearing initStatus is part of recording the failure, not a courtesy
	// each branch performs for itself. reconcileCities selects cities to
	// start by skipping any with a live initStatus entry, and it consults
	// that skip BEFORE the backoff and its config-mtime reset. So a branch
	// that records a failure but leaves the entry behind wedges the city out
	// of the loop for the life of the process: it logs "next retry in 10s"
	// and is then never selected again, and neither editing city.toml nor
	// `gc start` recovers it — only a supervisor restart does.
	//
	// Three of the branches below used to clear it and three did not, which
	// is what the split produced. Every call site either has already cleared
	// it (the pre-runtime branches, and publishManagedCity for everything
	// after it) or needs it cleared, so the delete belongs here, once.
	recordInitFailure := func(cityName, msg string) {
		fmt.Fprintln(stderr, logutil.FormatFatalLine(msg))                              //nolint:errcheck // best-effort stderr
		fmt.Fprintf(stderr, "gc supervisor: city '%s': %s (skipping)\n", cityName, msg) //nolint:errcheck
		var configMod time.Time
		if info, stErr := os.Stat(tomlPath); stErr == nil {
			configMod = info.ModTime()
		}
		bd := supervisorBDFingerprint(path)
		class := classifyInitFailureMessage(msg)
		cityBD, aheadSchema := "", 0
		if class == initFailureStoreAhead {
			cityBD = bd.path
			if cityBD == "" {
				cityBD = cityBDBinary(path)
			}
			aheadSchema, _ = storeAheadSchema(msg)
		}
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			initStatus map[string]cityInitProgress,
			initFailures map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(initStatus, path)
			ifrec := initFailures[path]
			if ifrec == nil {
				ifrec = &initFailRecord{lastError: retriedFailure}
				initFailures[path] = ifrec
			}
			// The previous failure's class: a database that waits for an
			// operator gets its remedy logged once per transition into its
			// class, then only when the next check is.
			prevClass := initFailureTransient
			if ifrec.lastError != "" {
				prevClass = classifyInitFailureMessage(ifrec.lastError)
			}
			// The count escalates the transient backoff, so a run of another
			// class does not carry into it: a transient failure right after a
			// migration's minute re-checks starts again at 10s, not at the
			// 5-minute ceiling those re-checks counted up to.
			if class != prevClass {
				ifrec.count = 0
			}
			ifrec.count++
			ifrec.dirAbsent = 0
			delay := initFailureBackoffDelay(ifrec.count, msg)
			ifrec.backoff = time.Now().Add(delay)
			ifrec.configMod = configMod
			ifrec.lastError = msg
			ifrec.bd = bd
			switch {
			case class == initFailureMigrationPending && prevClass != initFailureMigrationPending:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': beads store migration pending: bd refuses a database until an operator migrates it, and gc never migrates. Run `gc start %s` for the steps (back up first; the migration is one-way). Re-checking every %s.\n", cityName, shellQuotePath(path), delay) //nolint:errcheck
			case class == initFailureMigrationPending:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': beads store migration pending, next check in %s\n", cityName, delay) //nolint:errcheck
			case class == initFailureStoreAhead && prevClass != initFailureStoreAhead:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': beads store ahead of bd: a newer bd has migrated a database to schema v%d, past the schema the city's bd (%s) knows; install or pin a bd that knows schema v%d. Re-checking every %s, and at once when the bd binary changes.\n", cityName, aheadSchema, cityBD, aheadSchema, delay) //nolint:errcheck
			case class == initFailureStoreAhead:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': beads store ahead of bd, next check in %s\n", cityName, delay) //nolint:errcheck
			case isBDOutOfRangeMessage(msg):
				fmt.Fprintf(stderr, "gc supervisor: city '%s': STRUCTURAL init failure: the city's bd is outside the supported range; install or pin a supported bd, or set %s in the supervisor's environment, next check in %s\n", cityName, bdVersionGuardOverrideText(), delay) //nolint:errcheck
			case class == initFailureStructural:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': STRUCTURAL init failure (retrying cannot resolve this — needs an out-of-band fix; a changed bd binary retries at once), next check in %s\n", cityName, delay) //nolint:errcheck
			default:
				fmt.Fprintf(stderr, "gc supervisor: city '%s': init failure #%d, next retry in %s\n", cityName, ifrec.count, delay) //nolint:errcheck
			}
		})
	}

	// A worker site's city is the remote controller's: the supervisor builds
	// no runtime for it, whichever city the supervisor itself was started in.
	// Each attempt re-reads the descriptor, so removing a stray one clears it.
	if err := refuseCityStartOnWorkerSite(path); err != nil {
		emitPendingCityCreateFailure(cr, path, name, "city_init_failed", err, stderr)
		recordInitFailure(name, err.Error())
		return
	}

	if err := ensureLegacyNamedPacksCached(path); err != nil {
		emitPendingCityCreateFailure(cr, path, name, "pack_cache_failed", err, stderr)
		recordInitFailure(name, fmt.Sprintf("fetching packs: %v", err))
		return
	}

	// Load city config with provenance so WatchTargets covers included files.
	// System packs are appended as extra includes for normal pack expansion.
	cfg, prov, loadErr := loadSupervisorCityConfig(path)
	if loadErr != nil {
		emitPendingCityCreateFailure(cr, path, name, "city_config_failed", loadErr, stderr)

		// Auto-unregister cities whose city.toml has failed to load for
		// staleCityConfigLoadFailThreshold consecutive attempts. This
		// mirrors the dirAbsent handling above: a directory that still
		// exists but never yields a loadable config is exactly as dead
		// as one that's gone, and the capped init-failure backoff below
		// would otherwise retry it forever (#5313).
		var configFailCount int
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			_ map[string]cityInitProgress,
			initFailures map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			ifrec := initFailures[path]
			if ifrec == nil {
				ifrec = &initFailRecord{}
				initFailures[path] = ifrec
			}
			ifrec.configFail++
			configFailCount = ifrec.configFail
		})
		if configFailCount >= staleCityConfigLoadFailThreshold {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': city.toml failed to load for %d consecutive attempts (%v), auto-unregistering\n", name, configFailCount, loadErr) //nolint:errcheck
			if unregErr := reg.Unregister(path); unregErr != nil {
				fmt.Fprintf(stderr, "gc supervisor: city '%s': auto-unregister failed: %v\n", name, unregErr) //nolint:errcheck
			}
			cr.BatchUpdate(func(
				_ map[string]*managedCity,
				_ map[string]cityInitProgress,
				initFailures map[string]*initFailRecord,
				_ map[string]*panicRecord,
			) {
				delete(initFailures, path)
			})
			return
		}

		recordInitFailure(name, loadErr.Error())
		return
	}
	emitSupervisorLoadCityConfigWarnings(stderr, path, prov)

	// Config loaded successfully this cycle: clear any accumulated
	// config-load-failure streak so a transient failure doesn't count
	// toward the auto-unregister threshold above once the city
	// recovers on its own.
	cr.BatchUpdate(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if ifrec := initFailures[path]; ifrec != nil {
			ifrec.configFail = 0
		}
	})

	// Use registered name as authoritative identity. city.toml may keep a
	// different workspace.name because registration aliases are machine-local.
	cityName := name // from entry.EffectiveName()
	if liveName := cfg.Workspace.Name; liveName != "" && liveName != cityName {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': using registered name; city.toml workspace.name is %q\n", //nolint:errcheck
			cityName, liveName)
	}
	applyRuntimeCityIdentity(cfg, cityName)

	// Latch the session reconciler before any init: a refused city must not
	// start its bead store or open its event log.
	var reconcilerBoot strings.Builder
	wiring, wiringErr := newControllerWiringLoggingTo(cfg, path, reconcilerModeLookupEnv, stderr, &reconcilerBoot)
	logSupervisorReconcilerBoot(stderr, path, cityName, reconcilerBoot.String())
	if wiringErr != nil {
		emitPendingCityCreateFailure(cr, path, cityName, "session_reconciler_refused", wiringErr, stderr)
		recordInitFailure(cityName, wiringErr.Error())
		return
	}

	// A city this supervisor already runs holds its own controller lock, so
	// the lock below would refuse it as a foreign controller and record a
	// spurious init failure. publishManagedCity re-checks under its lock; this
	// is the early answer for the common case.
	if cr.Has(path) {
		return
	}

	// Take the controller lock BEFORE any init, as `gc start` does
	// (cmd_start.go): init starts the bead-store provider and builds the city
	// runtime, whose storage boot gate can create a binding (genesis). A start
	// that loses the lock — to a standalone controller, to `gc stop` retiring
	// the provider, to a storage migration holding it for its whole run — must
	// not have touched the city first. The lock is released on every return
	// below unless the city goroutine takes it over, and it is released last:
	// the deferred close runs after each branch's own cleanup.
	if err := ensureCityScaffold(path); err != nil {
		emitPendingCityCreateFailure(cr, path, cityName, "city_init_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("runtime scaffold: %v", err))
		return
	}
	lock, lockErr := acquireControllerLock(path)
	if lockErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': controller lock: %v\n", cityName, lockErr) //nolint:errcheck
		emitPendingCityCreateFailure(cr, path, cityName, "controller_lock_failed", lockErr, stderr)
		recordInitFailure(cityName, fmt.Sprintf("controller lock: %v", lockErr))
		return
	}
	lockHandedOff := false
	defer func() {
		if !lockHandedOff {
			lock.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
		}
	}()
	// This process may have resolved the city through the one-shot funnel on
	// an earlier boot, or while it was stopped and before a `gc storage
	// migrate`. The pre-registration reads below (the provider snapshot, the
	// v2 boot census) must not answer from that memo.
	retireCityFunnelForBoot(path)

	// Track initialization progress for the API.
	cr.BatchUpdate(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		_ map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		initStatus[path] = cityInitProgress{name: cityName, status: "loading_config"}
	})

	// Run critical city initialization (same steps as cmd_start.go).
	if err := supervisorPrepareCity(path, cityName, cfg, stderr, func(status string) {
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			initStatus map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			initStatus[path] = cityInitProgress{name: cityName, status: status}
		})
	}); err != nil {
		emitPendingCityCreateFailure(cr, path, cityName, "city_init_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("init: %v", err))
		return
	}

	runPostPrepareStep := func(status string, fn func() error) error {
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			initStatus map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			initStatus[path] = cityInitProgress{name: cityName, status: status}
		})
		started := supervisorBootStepNow()
		err := fn()
		if dur := supervisorBootStepNow().Sub(started); dur > supervisorBootStepReportThreshold {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': %s took %s\n", cityName, status, dur.Round(10*time.Millisecond)) //nolint:errcheck
		}
		return err
	}

	// Warn if city has its own API port.
	if cfg.API.Port > 0 {
		fmt.Fprintf(stderr, "gc supervisor: city '%s' has [api] port=%d which is ignored under supervisor mode\n", //nolint:errcheck
			cityName, cfg.API.Port)
	}

	// The city's K8s pod informer lives as long as the city: until its context
	// ends, or until this function gives up before the city goroutine owns it.
	adoptInformer, releaseInformer := leaseK8sPodInformer(true)
	defer releaseInformer()

	var sp runtime.Provider
	spErr := runPostPrepareStep("creating_session_provider", func() error {
		providerName := effectiveProviderName(cfg.Session.Provider)
		ctx := sessionProviderContextForCity(cfg, path, providerName)
		snapshot := loadProviderSessionSnapshot(ctx)
		resolvedSP, err := newSessionProviderFromContext(ctx, snapshot)
		if err != nil {
			return err
		}
		sp = resolvedSP
		return nil
	})
	if spErr != nil {
		emitPendingCityCreateFailure(cr, path, cityName, "session_provider_failed", spErr, stderr)
		recordInitFailure(cityName, fmt.Sprintf("session provider: %v", spErr))
		return
	}

	// Fail-fast image pre-check for container providers (same as doStart).
	if err := runPostPrepareStep("checking_agent_images", func() error {
		return checkAgentImages(sp, cfg.Agents, stderr)
	}); err != nil {
		emitPendingCityCreateFailure(cr, path, cityName, "agent_image_check_failed", err, stderr)
		recordInitFailure(cityName, err.Error())
		return
	}

	rec := events.Discard
	var eventProv events.Provider
	fr, frErr := openSupervisorCityEventsRecorder(path, cfg.Events, stderr)
	if frErr == nil {
		rec = fr
		eventProv = fr
	}

	// The O6 safety net, now that the bead store is up and the city's event
	// recorder is open, and before the socket or the runtime sees the latch: a default v2 its own boot would refuse
	// runs legacy, loudly (reconcile_boot_fallback.go).
	var fallbackLog strings.Builder
	_ = applyV2DefaultBootFallback(wiring, path, cityName, cfg, rec, &fallbackLog)
	if fallbackLog.Len() > 0 {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': %s", cityName, fallbackLog.String()) //nolint:errcheck
	}

	dops := newDrainOps(sp)
	poolSessions := computePoolSessions(cfg, cityName, path, sp)
	poolDeathHandlers := computePoolDeathHandlers(cfg, cityName, path, sp, stderr)
	watchTargets := config.WatchTargets(prov, cfg, path)
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, path)
	forceShutdown := &atomic.Bool{}
	cityCtx, cityCancel := context.WithCancel(context.Background())
	adoptInformer(cityCtx)
	done := make(chan struct{})
	mc := &managedCity{name: cityName, cancel: cityCancel, done: done, closer: fr}

	var cityRuntime *CityRuntime
	if err := runPostPrepareStep("building_city_runtime", func() error {
		var runtimeErr error
		cityRuntime, runtimeErr = newCityRuntime(wiring.runtimeParams(CityRuntimeParams{
			CityPath:                path,
			CityName:                cityName,
			TomlPath:                tomlPath,
			WatchTargets:            watchTargets,
			ConfigRev:               configRev,
			Cfg:                     cfg,
			SP:                      sp,
			Publication:             publication,
			BuildFn:                 supervisorBuildAgentsFn(path, cityName, stderr),
			BuildFnWithSessionBeads: supervisorBuildAgentsFnWithSessionBeads(path, cityName, stderr),
			Dops:                    dops,
			Rec:                     rec,
			PoolSessions:            poolSessions,
			PoolDeathHandlers:       poolDeathHandlers,
			ForceStopShutdown:       forceShutdown,
			TranscriptMetaEnabled:   transcriptmeta.Enabled(),
			OnStarted: func() {
				cr.UpdateCallback(path, func(m *managedCity) {
					m.started = true
				})
				emitPendingCityCreateResult(cr, path, cityName, stderr)
			},
			OnStatus: func(status string) {
				cr.UpdateCallback(path, func(m *managedCity) {
					m.status = status
				})
			},
			LogPrefix: "gc supervisor",
			Stdout:    stdout,
			Stderr:    stderr,
		}))
		return runtimeErr
	}); err != nil {
		// The recorder is this city's rotation owner: left open, its
		// [events.mirror] copier would hold the mirror lock for the life of
		// the supervisor, and every retry's copier would wait on it.
		cityCancel()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		emitPendingCityCreateFailure(cr, path, cityName, "city_runtime_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("city runtime: %v", err))
		return
	}
	mc.cr = cityRuntime

	// Wire API state.
	var cs *controllerState
	if err := runPostPrepareStep("opening_controller_state", func() error {
		cs = newControllerStateWithRoutes(cityCtx, cityRuntime.storageRoutes, cfg, sp, eventProv, cityName, path)
		return nil
	}); err != nil {
		// The runtime is already built, and it holds this city's storage
		// binding, its trace file and its workspace services. Abandoning it
		// here would leave the engine open for the life of the supervisor —
		// including across the next attempt to start this same city.
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		emitPendingCityCreateFailure(cr, path, cityName, "controller_state_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("controller state: %v", err))
		return
	}
	cs.ct = cityRuntime.crashTrack()
	wireControllerWakeSignals(cs, wiring.wake)
	cs.configDirty = wiring.configDirty
	cs.services = cityRuntime.svc
	cityRuntime.setControllerState(cs)

	// One-time startup hygiene: release stale runtime name claims held by
	// closed configured named-session beads so on-demand respawn is not
	// blocked by pre-fix legacy entries inherited across a supervisor
	// restart (ga-n2d Gap C). Best-effort, mirrors runController — a sweep
	// failure must never block city startup.
	_ = runPostPrepareStep("releasing_stale_name_claims", func() error {
		if released, err := releaseStaleNameClaimsAtStartup(cs, cfg, cityName); err != nil {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': stale name-claim sweep: %v\n", cityName, err) //nolint:errcheck
		} else if released > 0 {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': released %d stale configured name claim(s) at startup\n", cityName, released) //nolint:errcheck
		}
		return nil
	})

	_ = runPostPrepareStep("starting_bead_event_watcher", func() error {
		cs.startBeadEventWatcher(cityCtx)
		cs.startAutocloseSweep(cityCtx)
		cs.startOpSweep(cityCtx)
		cs.startConversationLaneHost(cityCtx, wiring.mode)
		cs.startMaintenanceLoop(cityCtx)
		return nil
	})

	// G13 §6 sweep-before-serve: reconcile this city's orphan in_flight
	// rig-create idem records before it is published into the registry (and
	// thus before the SupervisorMux can route a rig-create/sling request to
	// it), so a same-id retry can never re-clone over un-torn-down debris.
	_ = runPostPrepareStep("sweeping_rig_provisions", func() error {
		if err := cs.sweepOrphanRigProvisions(cityCtx); err != nil {
			fmt.Fprintf(stderr, "api: rig-create boot sweep (%s): %v\n", cityName, err) //nolint:errcheck // best-effort stderr
		}
		return nil
	})

	// Run pool on_boot hooks (same as runController does).
	if err := runPostPrepareStep("running_pool_on_boot", func() error {
		runPoolOnBoot(cfg, path, shellRunHook, stderr)
		return nil
	}); err != nil {
		// Same as the controller-state branch above: the runtime is built,
		// so it is shut down rather than abandoned with its storage binding
		// still open.
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		emitPendingCityCreateFailure(cr, path, cityName, "pool_on_boot_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("pool on_boot: %v", err))
		return
	}

	// Insert into map BEFORE launching goroutine to prevent races
	// where an early panic deletes a non-existent entry, leaving a
	// zombie after the post-launch insertion.
	alreadyRunning := publishManagedCity(cr, path, mc)
	if !alreadyRunning {
		forgetSupervisorReconcilerBoot(path)
	}
	if alreadyRunning {
		cr.BatchUpdate(func(
			_ map[string]*managedCity,
			initStatus map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(initStatus, path)
		})
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		return
	}

	// The lock holder — and only the lock holder — is this process's
	// residency answer for the city. The runtime above already opened its
	// binding, but registering it at construction time would let a
	// replacement that LOSES this lock repoint the live city's release
	// sweeps at a handle it is about to close. Same reason the socket is
	// started after the lock rather than before it.
	registerResidencyRoutes(path, cityRuntime.storageRoutes, cityRuntime.cityBeadStore)

	// Start controller socket AFTER the alreadyRunning check so we
	// never destroy a live city's socket or leak a listener.
	sockPath := controllerSocketPath(path)
	lis, lisErr := startControllerSocket(path, controllerHostingSupervisor, cityCancel, forceShutdown, wiring.configDirty, wiring.reloadReqCh, wiring.convergenceReqCh, wiring.wake)
	if lisErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': controller socket: %v\n", cityName, lisErr) //nolint:errcheck
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		cr.BatchUpdate(func(
			cities map[string]*managedCity,
			_ map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(cities, path)
		})
		emitPendingCityCreateFailure(cr, path, cityName, "controller_socket_failed", lisErr, stderr)
		recordInitFailure(cityName, fmt.Sprintf("controller socket: %v", lisErr))
		return
	}

	// Generate controller token for convergence ACL
	// (mirrors runController in controller.go).
	controllerToken, tokenErr := convergence.GenerateToken()
	if tokenErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': controller token: %v\n", cityName, tokenErr) //nolint:errcheck
		lis.Close()                                                                                 //nolint:errcheck
		os.Remove(sockPath)                                                                         //nolint:errcheck
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		cr.BatchUpdate(func(
			cities map[string]*managedCity,
			_ map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(cities, path)
		})
		emitPendingCityCreateFailure(cr, path, cityName, "controller_token_failed", tokenErr, stderr)
		recordInitFailure(cityName, fmt.Sprintf("controller token: %v", tokenErr))
		return
	}
	_ = controllerToken // available for future waves via function parameters
	if err := convergence.WriteToken(path, controllerToken); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': writing controller token: %v\n", cityName, err) //nolint:errcheck
		lis.Close()                                                                                    //nolint:errcheck
		os.Remove(sockPath)                                                                            //nolint:errcheck
		cityCancel()
		cityRuntime.shutdown()
		if fr != nil {
			fr.Close() //nolint:errcheck
		}
		cr.BatchUpdate(func(
			cities map[string]*managedCity,
			_ map[string]cityInitProgress,
			_ map[string]*initFailRecord,
			_ map[string]*panicRecord,
		) {
			delete(cities, path)
		})
		emitPendingCityCreateFailure(cr, path, cityName, "controller_token_write_failed", err, stderr)
		recordInitFailure(cityName, fmt.Sprintf("controller token write: %v", err))
		return
	}

	// Capture the socket's os.FileInfo so the goroutine can perform
	// ownership-safe socket removal on exit via os.SameFile — a
	// replacement city that re-bound the same path won't have its
	// socket unlinked. Uses os.SameFile for cross-platform safety.
	sockInfo, _ := os.Stat(sockPath)

	// Disable automatic socket unlinking on listener close so our
	// ownership-safe removal logic is the sole path for cleanup.
	// Without this, l.Close() unconditionally unlinks the socket
	// file, defeating the SameFile check.
	if ul, ok := lis.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}

	lockHandedOff = true // the city goroutine releases it last
	go func(n, p string, cityFr *events.FileRecorder, l net.Listener, sock string, origSockInfo os.FileInfo, lk *os.File) {
		// Recovery and close(done) defer is pushed FIRST so it
		// executes LAST (Go LIFO), preserving the invariant that
		// completion is signaled only after all resource cleanup.
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(stderr, "gc supervisor: city '%s' panicked: %v\n", n, r) //nolint:errcheck
				reqID, hasReqID, consumeErr := cr.ConsumePendingRequestID(p)
				if consumeErr != nil {
					fmt.Fprintf(stderr, "gc supervisor: city '%s': consume pending request_id for city.create panic event failed (path=%s): %v\n", n, p, consumeErr) //nolint:errcheck
				}
				if hasReqID {
					if supRec := cr.SupervisorEventRecorder(); supRec != nil {
						api.EmitTypedEvent(supRec, events.RequestFailed, n, api.RequestFailedPayload{
							RequestID:    reqID,
							Operation:    api.RequestOperationCityCreate,
							ErrorCode:    "internal_error",
							ErrorMessage: fmt.Sprintf("panic: %v", r),
						})
					}
				}
				// Gracefully stop agents so they aren't orphaned.
				// Wrap in recovery to prevent nested panic from crashing
				// the entire supervisor.
				func() {
					defer func() { recover() }() //nolint:errcheck
					cityRuntime.shutdown()
				}()
				quiesceErr := quiesceCityStoreWork(mc, stderr)
				if quiesceErr == nil {
					if err := shutdownBeadsProvider(p); err != nil {
						fmt.Fprintf(stderr, "gc supervisor: city '%s': bead store: %v\n", n, err) //nolint:errcheck
					}
				} else {
					fmt.Fprintf(stderr, "gc supervisor: city '%s': bead store: %v\n", n, quiesceErr) //nolint:errcheck
				}
				// Close the file recorder. A normal exit leaves it to the
				// stop that removed the city (mc.closer), unless none did.
				if cityFr != nil {
					cityFr.Close() //nolint:errcheck
				}
				// Record panic for crash-loop backoff and remove from
				// cities map in a single batch update.
				cr.BatchUpdate(func(
					cities map[string]*managedCity,
					_ map[string]cityInitProgress,
					_ map[string]*initFailRecord,
					panicHistory map[string]*panicRecord,
				) {
					pr := panicHistory[p]
					if pr == nil {
						pr = &panicRecord{}
						panicHistory[p] = pr
					}
					pr.count++
					// Exponential backoff: 10s, 20s, 40s, ... capped at 5 min.
					exp := pr.count - 1
					if exp > 5 {
						exp = 5 // prevent int overflow at high panic counts
					}
					delay := time.Duration(10<<exp) * time.Second
					if delay > 5*time.Minute {
						delay = 5 * time.Minute
					}
					pr.backoff = time.Now().Add(delay)
					fmt.Fprintf(stderr, "gc supervisor: city '%s' panic #%d, next retry in %s\n", n, pr.count, delay) //nolint:errcheck
					deleteManagedCityIfCurrent(cities, p, mc)
				})
			} else {
				// Normal exit (context canceled) — reset panic counter
				// and remove from map in a single critical section.
				removed := false
				cr.BatchUpdate(func(
					cities map[string]*managedCity,
					_ map[string]cityInitProgress,
					_ map[string]*initFailRecord,
					panicHistory map[string]*panicRecord,
				) {
					delete(panicHistory, p)
					removed = deleteManagedCityIfCurrent(cities, p, mc)
				})
				// A stop removes the city from the map before it cancels
				// it, then closes the recorder via mc.closer. A city canceled
				// in place (its controller socket's stop) removed itself
				// just now, so no stop will: close the recorder here, outside
				// the registry lock, or its [events.mirror] copier holds the
				// mirror lock for the life of the supervisor.
				if removed && cityFr != nil {
					cityFr.Close() //nolint:errcheck
				}
			}
			// Signal completion last — ensures all cleanup is done before
			// waiters (shutdown/unregister paths) proceed.
			close(done)
		}()
		// Resource cleanup defers pushed AFTER recovery/done so they
		// execute BEFORE it in LIFO order: resources are released,
		// then done is closed.
		defer lk.Close()                 //nolint:errcheck // release controller lock (last released)
		defer convergence.RemoveToken(p) //nolint:errcheck // best-effort cleanup
		defer func() {
			// Ownership-safe socket removal: only unlink if the
			// on-disk file is the same one we created, so a
			// replacement city's socket is never destroyed.
			if origSockInfo != nil {
				if cur, err := os.Stat(sock); err == nil {
					if os.SameFile(origSockInfo, cur) {
						os.Remove(sock) //nolint:errcheck
					}
				}
			}
		}()
		defer l.Close() //nolint:errcheck // close listener (after socket removal)
		defer telemetry.RecordControllerLifecycle(context.Background(), "stopped")
		cityRuntime.run(cityCtx)
	}(cityName, path, fr, lis, sockPath, sockInfo, lock)

	// Recorded after newCityRuntime: its order dispatcher read the event head
	// its never-run event orders start from, so an order on controller.started
	// sees this one.
	rec.Record(events.Event{Type: events.ControllerStarted, Actor: "gc"})
	telemetry.RecordControllerLifecycle(context.Background(), "started")
	fmt.Fprintf(stdout, "Launching city '%s' (%s)\n", cityName, path) //nolint:errcheck
	warnBdInventoryAtControllerStart(path, cfg, rec)
}

func emitPendingCityCreateResult(cr *cityRegistry, path, cityName string, stderr io.Writer) {
	reqID, hasReqID, consumeErr := cr.ConsumePendingRequestID(path)
	if consumeErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': consume pending request_id for city.create completion event failed (path=%s): %v\n", cityName, path, consumeErr) //nolint:errcheck
	}
	if supRec := cr.SupervisorEventRecorder(); supRec != nil && hasReqID {
		api.EmitTypedEvent(supRec, events.RequestResultCityCreate, cityName, api.CityCreateSucceededPayload{
			RequestID: reqID,
			Name:      cityName,
			Path:      path,
		})
	}
}

func emitPendingCityCreateFailure(cr *cityRegistry, path, cityName, errorCode string, err error, stderr io.Writer) {
	reqID, hasReqID, consumeErr := cr.ConsumePendingRequestID(path)
	if consumeErr != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': consume pending request_id for city.create failure event failed (path=%s): %v\n", cityName, path, consumeErr) //nolint:errcheck
	}
	if !hasReqID {
		return
	}
	if supRec := cr.SupervisorEventRecorder(); supRec != nil {
		api.EmitTypedEvent(supRec, events.RequestFailed, cityName, api.RequestFailedPayload{
			RequestID:    reqID,
			Operation:    api.RequestOperationCityCreate,
			ErrorCode:    errorCode,
			ErrorMessage: err.Error(),
		})
	}
}

func emitCityUnregisterTerminalEvent(rec events.Recorder, requestID, cityName, path string, stopErr error) {
	if stopErr == nil {
		api.EmitTypedEvent(rec, events.RequestResultCityUnregister, cityName, api.CityUnregisterSucceededPayload{
			RequestID: requestID,
			Name:      cityName,
			Path:      path,
		})
		return
	}
	api.EmitTypedEvent(rec, events.RequestFailed, cityName, api.RequestFailedPayload{
		RequestID:    requestID,
		Operation:    api.RequestOperationCityUnregister,
		ErrorCode:    "city_unregister_failed",
		ErrorMessage: stopErr.Error(),
	})
}

var supervisorLoadWarningSeen sync.Map

func emitSupervisorLoadCityConfigWarnings(w io.Writer, cityPath string, prov *config.Provenance) {
	if w == nil || prov == nil || len(prov.Warnings) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(prov.Warnings))
	for _, warning := range prov.Warnings {
		if !shouldEmitLoadCityConfigWarning(warning) {
			continue
		}
		if _, dup := seen[warning]; dup {
			continue
		}
		seen[warning] = struct{}{}
		key := filepath.Clean(cityPath) + "\x00" + warning
		if _, loaded := supervisorLoadWarningSeen.LoadOrStore(key, struct{}{}); loaded {
			continue
		}
		fmt.Fprintln(w, warning) //nolint:errcheck // best-effort warning emission
	}
}

func publishManagedCity(cr *cityRegistry, path string, mc *managedCity) bool {
	var alreadyRunning bool
	cr.BatchUpdate(func(
		cities map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		// Re-check: another goroutine might have added this city while we
		// were initializing outside the lock.
		if _, running := cities[path]; running {
			alreadyRunning = true
			return
		}
		// The controller state and per-city API are wired at this point, but
		// initial reconciliation has not yet materialized startup session
		// beads. Keep the city in startup status until CityRuntime.OnStarted
		// runs after that reconciliation completes.
		mc.status = "starting_agents"
		cities[path] = mc
		mc.markPublished(path)
		delete(initStatus, path)
		delete(initFailures, path) // clear backoff on successful init
	})
	return alreadyRunning
}

func loadSupervisorCityConfig(cityPath string) (*config.City, *config.Provenance, error) {
	return loadCityConfigWithBuiltinPacks(cityPath)
}

// supervisorPrepareCity is the supervisor's per-city init step: a seam, so a
// test can observe that it runs only under the controller lock.
var supervisorPrepareCity = prepareCityForSupervisor

// prepareCityForSupervisor runs the critical city initialization steps
// that cmd_start.go performs before runController. Without these, cities
// would have no formulas, no bead stores, and no resolved rig paths.
func prepareCityForSupervisor(cityPath, cityName string, cfg *config.City, stderr io.Writer, progress func(string)) error {
	runStep := func(status string, fn func() error) error {
		if progress != nil && status != "" {
			progress(status)
		}
		started := time.Now()
		err := fn()
		if dur := time.Since(started); dur > time.Second {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': %s took %s\n", cityName, status, dur.Round(10*time.Millisecond)) //nolint:errcheck
		}
		return err
	}

	// Validate rigs.
	if err := config.ValidateRigs(cfg.Rigs, config.EffectiveHQPrefix(cfg)); err != nil {
		return fmt.Errorf("validate rigs: %w", err)
	}
	if err := config.ValidateRigFederationLayout(cityPath, cfg); err != nil {
		return fmt.Errorf("validate rigs: %w", err)
	}
	for _, w := range config.RigFederationWarnings(cfg.Rigs) {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s\n", cityName, w) //nolint:errcheck // best-effort stderr
	}
	if err := config.ValidateServices(cfg.Services); err != nil {
		return fmt.Errorf("validate services: %w", err)
	}
	if err := config.ValidateWebhooks(cfg.Webhooks); err != nil {
		return fmt.Errorf("validate webhooks: %w", err)
	}
	if err := workspacesvc.ValidateRuntimeSupport(cfg.Services); err != nil {
		return fmt.Errorf("validate services: %w", err)
	}

	// The bd version range, before anything runs bd (PHASE3 P3-08).
	if err := supervisorCheckBDRange(cityPath, cityName, stderr); err != nil {
		return err
	}

	// Refresh builtin packs after config validation so commands and managed
	// provider assets are present before the bead lifecycle starts.
	// gc-beads-bd now ships inside the bd pack's assets/scripts/ and is
	// materialized alongside the rest of the pack content.
	if err := EnsureBuiltinRuntimeAssets(cityPath, os.Stderr); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': builtin packs: %v\n", cityName, err) //nolint:errcheck
		// Non-fatal.
	}

	// Install local agent hooks after builtin packs are refreshed.
	ensureInitArtifacts(cityPath, stderr, "gc supervisor")

	// Resolve rig paths and start bead store lifecycle.
	resolveRigPaths(cityPath, cfg.Rigs)
	if err := runStep("starting_bead_store", func() error {
		return startBeadsLifecycle(cityPath, cityName, cfg, stderr)
	}); err != nil {
		return fmt.Errorf("beads lifecycle: %w", err)
	}

	// Post-startup bead provider health check.
	if err := runStep("checking_bead_store_health", func() error {
		return healthBeadsProvider(cityPath)
	}); err != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': beads health: %v\n", cityName, err) //nolint:errcheck
		// Non-fatal.
	}
	// One live city per bead store: refuse the city while another live city
	// uses one of its stores as the same rig, or either city uses it as its
	// city store, before the start's own writes to them (the blocked-flag
	// repair, the controller). The refusal is an ordinary init failure,
	// retried on the short backoff, so the city starts once the other city
	// stops or its record expires.
	if err := runStep("checking_shared_bead_stores", func() error {
		return checkSharedBeadStores(cityPath, cityName, cfg, stderr, fmt.Sprintf("gc supervisor: city '%s'", cityName))
	}); err != nil {
		return err
	}
	// One-shot is_blocked repair after a bd upgrade (beads#7037). Best-effort:
	// it warns and retries on the next start instead of failing this one.
	_ = runStep("repairing_blocked_flags", func() error {
		startRepairBlockedFlags(cityPath, cfg, stderr, fmt.Sprintf("gc supervisor: city '%s'", cityName))
		return nil
	})

	// Resolve formula symlinks.
	// System formulas/orders now arrive via the core bootstrap pack.
	if progress != nil {
		progress("resolving_formulas")
	}
	if len(cfg.FormulaLayers.City) > 0 {
		if err := runStep("resolving_city_formulas", func() error {
			return ResolveFormulas(cityPath, cfg.FormulaLayers.City)
		}); err != nil {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': city formulas: %v\n", cityName, err) //nolint:errcheck
		}
	}
	for _, r := range cfg.Rigs {
		layers, ok := cfg.FormulaLayers.Rigs[r.Name]
		if !ok || len(layers) == 0 {
			// Rigs without explicit formula layers inherit city formulas
			// so pool agents can use default sling formulas (mol-do-work).
			layers = cfg.FormulaLayers.City
		}
		if len(layers) > 0 {
			status := fmt.Sprintf("resolving_rig_formulas:%s", r.Name)
			if err := runStep(status, func() error {
				return ResolveFormulas(r.Path, layers)
			}); err != nil {
				fmt.Fprintf(stderr, "gc supervisor: city '%s': rig %q formulas: %v\n", cityName, r.Name, err) //nolint:errcheck
			}
		}
	}

	// Prune legacy top-level scripts/ symlinks left by pre-PackV2 runtimes.
	if progress != nil {
		progress("pruning_legacy_scripts")
	}
	pruneLegacyConfiguredScripts(cityPath, cfg, func(scope string, err error) {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': pruning legacy %s scripts: %v\n", cityName, scope, err) //nolint:errcheck
	})

	// Validate agents.
	if err := runStep("validating_agents", func() error {
		return config.ValidateAgents(cfg.Agents)
	}); err != nil {
		return fmt.Errorf("validate agents: %w", err)
	}

	// Skill collision validation precedes materialization so a
	// collision cannot produce half-written sinks. Errors abort the
	// tick without touching materialization state; the operator
	// sees the collision message on the supervisor's stderr stream.
	if err := runStep("validating_skill_collisions", func() error {
		return checkSkillCollisions(cfg, cityPath)
	}); err != nil {
		return fmt.Errorf("validate skill collisions: %w", err)
	}

	// Stage-1 skill materialization. Runs on every tick so
	// catalog edits land without requiring a supervisor restart.
	// Idempotent — converged passes create nothing new.
	// runStage1SkillMaterialization logs all errors inline and
	// returns nil; this step cannot fail the tick.
	_ = runStep("materializing_skills", func() error {
		return runStage1SkillMaterialization(cityPath, cfg, stderr)
	})

	if err := runStep("projecting_mcp", func() error {
		return runStage1MCPProjection(cityPath, cfg, exec.LookPath, stderr)
	}); err != nil {
		return fmt.Errorf("project MCP: %w", err)
	}

	// Validate install_agent_hooks (workspace + all agents).
	if err := runStep("validating_hooks", func() error {
		if ih := cfg.Workspace.InstallAgentHooks; len(ih) > 0 {
			if err := hooks.Validate(ih); err != nil {
				return fmt.Errorf("workspace hooks: %w", err)
			}
		}
		for _, a := range cfg.Agents {
			if len(a.InstallAgentHooks) > 0 {
				if err := hooks.Validate(a.InstallAgentHooks); err != nil {
					return fmt.Errorf("agent %q hooks: %w", a.QualifiedName(), err)
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}

	return nil
}

// effectiveProviderName returns the runtime provider selection after applying
// the GC_SESSION override and the platform default.
func effectiveProviderName(configured string) string {
	result := configured
	if v := os.Getenv("GC_SESSION"); v != "" {
		result = v
	}
	if result == "" {
		return sessionProviderRuntimeDefault
	}
	return result
}

// supervisorBuildAgentsFn returns a buildFn suitable for CityRuntimeParams.
// It delegates to buildDesiredState with a stable beacon timestamp.
func supervisorBuildAgentsFn(cityPath, cityName string, stderr io.Writer) func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
	beaconTime := time.Now()
	return func(c *config.City, sp runtime.Provider, store beads.Store) DesiredStateResult {
		return buildDesiredState(cityName, cityPath, beaconTime, c, sp, store, stderr)
	}
}

func supervisorBuildAgentsFnWithSessionBeads(cityPath, cityName string, stderr io.Writer) func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
	beaconTime := time.Now()
	return func(c *config.City, sp runtime.Provider, store beads.Store, rigStores map[string]beads.Store, sessionBeads *sessionBeadSnapshot, trace *sessionReconcilerTraceCycle) DesiredStateResult {
		return buildDesiredStateWithSessionBeadsAt(
			cityName,
			cityPath,
			beaconTime,
			time.Now(),
			c,
			sp,
			store,
			rigStores,
			sessionBeads,
			trace,
			stderr,
		)
	}
}

// cityInitProgress tracks the initialization status of a city that is
// being prepared but has not yet been inserted into the cities map.
type cityInitProgress struct {
	name   string
	status string
}

// Compile-time check that *cityRegistry satisfies api.CityResolver.
var _ api.CityResolver = (*cityRegistry)(nil)
