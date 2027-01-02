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
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/emergency"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/platform/filelock"
	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/telemetry"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

var (
	errControllerAlreadyRunning = errors.New("controller already running")
	errControllerUnavailable    = errors.New("controller unavailable")
	errControllerUnresponsive   = errors.New("controller unresponsive")
)

type controllerCommandError struct {
	op           string
	err          error
	unavailable  bool
	unresponsive bool
}

func (e controllerCommandError) Error() string {
	if e.op == "" {
		if e.err == nil {
			return "controller command failed"
		}
		return e.err.Error()
	}
	if e.err == nil {
		return e.op
	}
	return fmt.Sprintf("%s: %v", e.op, e.err)
}

func (e controllerCommandError) Unwrap() error {
	return e.err
}

func (e controllerCommandError) Is(target error) bool {
	return (target == errControllerUnavailable && e.unavailable) ||
		(target == errControllerUnresponsive && e.unresponsive)
}

const (
	controllerIdentityCommand        = "identify"
	sessionCircuitResetCommandPrefix = "session-circuit-reset:"
)

type controllerHostingMode string

const (
	controllerHostingUnknown    controllerHostingMode = ""
	controllerHostingStandalone controllerHostingMode = "standalone"
	controllerHostingSupervisor controllerHostingMode = "supervisor"
)

func (m controllerHostingMode) known() bool {
	return m == controllerHostingStandalone || m == controllerHostingSupervisor
}

type controllerIdentityReply struct {
	PID         int                   `json:"pid"`
	HostingMode controllerHostingMode `json:"hosting_mode"`
	// SessionReconciler is the session reconciler the controller latched at
	// boot ("legacy" or "v2"); empty from a controller that predates it.
	SessionReconciler string `json:"session_reconciler,omitempty"`
	// ProcessManager names the outside process manager that owns this
	// controller's lifecycle (a container runtime or service manager), as
	// declared by the deployment through GC_PROCESS_MANAGER. Stopping such a
	// controller ends the managed process; nothing hands it over to the
	// supervisor afterwards. Empty when the deployment declares none.
	ProcessManager string `json:"process_manager,omitempty"`
}

// processManagerEnv and processManagerCityEnv are how a deployment declares
// that an outside process manager owns a city's controller, e.g.
// GC_PROCESS_MANAGER=docker and GC_PROCESS_MANAGER_CITY=/city in a container
// image whose entrypoint runs "gc start --foreground /city", or
// GC_PROCESS_MANAGER=systemd in a service unit. It is an explicit contract
// rather than an inference from process ancestry: a wrapper shell hides a
// managed controller from its init, and a hand-started controller orphaned
// to PID 1 has no manager at all.
//
// The declaration must name the city it covers. Agent sessions and other
// children of the managed controller inherit its environment, so a separate
// city one of them starts (a test city, an isolated workflow) sees the same
// variables; binding them to the managed city's path keeps that controller
// from claiming a manager that does not own it. Two controllers cannot serve
// one city path at once (controller.lock), so the binding is unambiguous.
const (
	processManagerEnv     = "GC_PROCESS_MANAGER"
	processManagerCityEnv = "GC_PROCESS_MANAGER_CITY"
)

// controllerProcessManager returns the process manager the deployment
// declared for the controller of cityPath, or "" when it declared none or
// declared one for a different city. The value is a display name, so it is
// trimmed and capped.
func controllerProcessManager(getenv func(string) string, cityPath string) string {
	name := strings.TrimSpace(getenv(processManagerEnv))
	if name == "" {
		return ""
	}
	declaredCity := strings.TrimSpace(getenv(processManagerCityEnv))
	if declaredCity == "" || !pathutil.SamePath(declaredCity, cityPath) {
		return ""
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

type sessionCircuitResetRequest struct {
	Identity  string `json:"identity"`
	SessionID string `json:"session_id,omitempty"`
}

type sessionCircuitResetReply struct {
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

// controllerSocketPath returns the local endpoint path for controller commands.
// It uses the canonical .gc/controller.sock location for short city paths,
// but falls back to a deterministic short path when that pathname is too
// close to the platform's endpoint length limit.
func controllerSocketPath(cityPath string) string {
	canonicalCityPath := normalizePathForCompare(cityPath)
	canonicalLegacy := filepath.Join(canonicalCityPath, ".gc", "controller.sock")
	if len(canonicalLegacy) <= localsocket.PathLimit {
		return canonicalLegacy
	}
	sum := sha256.Sum256([]byte(canonicalCityPath))
	return filepath.Join(localsocket.FallbackDir("gascity-controller"), fmt.Sprintf("%x.sock", sum[:16]))
}

// acquireControllerLock takes an exclusive flock on .gc/controller.lock.
// Returns the locked file (caller must defer Close) or an error if another
// controller is already running.
func acquireControllerLock(cityPath string) (*os.File, error) {
	path := filepath.Join(cityPath, ".gc", "controller.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening controller lock: %w", err)
	}
	if _, err := filelock.Acquire(f, filelock.Options{Mode: filelock.Exclusive, NonBlocking: true, Label: path}); err != nil {
		f.Close() //nolint:errcheck // closing after flock failure
		return nil, errControllerAlreadyRunning
	}
	return f, nil
}

// startControllerSocket listens on a Unix socket at .gc/controller.sock.
// When a client sends "stop\n", cancelFn is called to shut down the
// controller loop. convergenceReqCh is used to route convergence commands
// to the event loop for serialized processing. Returns the listener for cleanup.
func startControllerSocket(
	cityPath string,
	hostingMode controllerHostingMode,
	cancelFn context.CancelFunc,
	forceShutdown *atomic.Bool,
	dirty *atomic.Bool,
	reloadReqCh chan reloadRequest,
	convergenceReqCh chan convergenceRequest,
	wake *controllerWake,
) (net.Listener, error) {
	if !hostingMode.known() {
		return nil, fmt.Errorf("starting controller socket: invalid hosting mode %q", hostingMode)
	}
	sockPath := controllerSocketPath(cityPath)
	// The controller socket lives inside the city's own .gc directory, which
	// the city owns and this call does not re-own: MkdirAll's mode applies
	// only when .gc has to be created. Reachability of the socket therefore
	// follows the city directory on every platform.
	lis, err := localsocket.Listen(sockPath, localsocket.Options{DirMode: 0o700, SocketMode: 0o600})
	if err != nil {
		return nil, fmt.Errorf("listening on controller socket: %w", err)
	}
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return // listener closed
			}
			go handleControllerConn(conn, cityPath, hostingMode, cancelFn, forceShutdown, dirty, reloadReqCh, convergenceReqCh, wake)
		}
	}()
	return lis, nil
}

// handleControllerConn reads from a connection and dispatches commands.
// Supported commands: "stop" (shutdown), "stop-force" (shutdown without
// interrupt grace), "ping" (legacy liveness check, returns numeric PID),
// "identify" (typed process identity and the latched session reconciler),
// "converge:{json}" (convergence commands routed to event loop),
// "reconciler-mode" (the session reconciler this controller latched, for
// lane passes outside it), "v2-pass" (the v2 planner's last pass, for
// doctor), "ledger-feed" (the journal feeds' status, for doctor),
// "lane:<conversation>[:<row id>[,<row id>...]]" (a conversation-lane
// doorbell naming the journal rows to refresh, replying ok, "ok, rows
// waiting for a retry: <n>", no-host or refused <reason>; laneReplyPoked
// reads the reply), "lane-status" (the conversation-lane
// host's status, for doctor), "demand-ready" (the v2 controller's watch of
// its live demand Ready reads, for doctor), and "storage-verdict" (this
// process's live containment lease for cityPath, or no reply at all when none is
// registered or none has been captured yet; #9237 follow-up).
func handleControllerConn(
	conn net.Conn,
	cityPath string,
	hostingMode controllerHostingMode,
	cancelFn context.CancelFunc,
	forceShutdown *atomic.Bool,
	dirty *atomic.Bool,
	reloadReqCh chan reloadRequest,
	convergenceReqCh chan convergenceRequest,
	wake *controllerWake,
) {
	defer conn.Close()                                 //nolint:errcheck // best-effort cleanup
	conn.SetDeadline(time.Now().Add(95 * time.Second)) //nolint:errcheck // symmetric read+write deadline; 5s margin over 30s enqueue + 60s reply
	scanner := bufio.NewScanner(conn)
	// Increase scanner buffer for convergence commands which may carry large payloads.
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	if scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "stop":
			cancelFn()
			conn.Write([]byte("ok\n")) //nolint:errcheck // best-effort ack
		case line == "stop-force":
			if forceShutdown != nil {
				forceShutdown.Store(true)
			}
			cancelFn()
			conn.Write([]byte("ok\n")) //nolint:errcheck // best-effort ack
		case line == "ping":
			fmt.Fprintf(conn, "%d\n", os.Getpid()) //nolint:errcheck // best-effort
		case line == controllerIdentityCommand:
			writeJSONLine(conn, controllerIdentityReply{PID: os.Getpid(), HostingMode: hostingMode, SessionReconciler: wake.latchedModeName(), ProcessManager: controllerProcessManager(os.Getenv, cityPath)})
		case line == "poke" || strings.HasPrefix(line, pokeKeyedCommandPrefix):
			// "poke" or "poke:<json key>" (see reconcile_enqueue.go): a
			// non-blocking enqueue for event-driven wake, e.g. after sling
			// assigns work or a session is drained. Key-less = allocator.
			key, _ := parsePokeSocketCommand(line)
			wake.Enqueue(wakeReasonSocket, key)
			conn.Write([]byte("ok\n")) //nolint:errcheck // best-effort ack
		case line == "reload":
			if dirty != nil {
				dirty.Store(true)
			}
			wake.WakeMaintenance()
			conn.Write([]byte("ok\n")) //nolint:errcheck // best-effort ack
		case strings.HasPrefix(line, "reload:"):
			handleReloadSocketCmd(conn, line[len("reload:"):], reloadReqCh)
		case line == "control-dispatcher":
			wake.Enqueue(wakeReasonSocket, reconcilekey.ControlDispatch())
			conn.Write([]byte("ok\n")) //nolint:errcheck // best-effort ack
		case strings.HasPrefix(line, sessionCircuitResetCommandPrefix):
			handleSessionCircuitResetSocketCmd(conn, cityPath, line[len(sessionCircuitResetCommandPrefix):])
		case strings.HasPrefix(line, "converge:"):
			handleConvergeSocketCmd(conn, line[len("converge:"):], convergenceReqCh)
		case strings.HasPrefix(line, "trace-arm:"):
			if handleTraceSocketCmd(conn, cityPath, "start", line[len("trace-arm:"):]) {
				wake.Enqueue(wakeReasonTrace, reconcilekey.Allocator()) // key-less: trace applies city-wide
			}
		case strings.HasPrefix(line, "trace-stop:"):
			if handleTraceSocketCmd(conn, cityPath, "stop", line[len("trace-stop:"):]) {
				wake.Enqueue(wakeReasonTrace, reconcilekey.Allocator()) // key-less: trace applies city-wide
			}
		case line == "trace-status":
			handleTraceStatusSocketCmd(conn, cityPath)
		case line == reconcilerModeCommand:
			if reply, ok := reconcilerModeReplyFor(wake); ok {
				writeJSONLine(conn, reply)
			}
		case line == v2PassCommand:
			writeJSONLine(conn, wake.v2PassStatus(time.Now()))
		case line == ledgerFeedStatusCommand:
			writeJSONLine(conn, ledgerFeedStatusFor(cityPath, time.Now()))
		case line == storageVerdictCommand:
			// Slice 1 (#9237 follow-up): the controller's own containment
			// lease, keyed by canonical city path like ledgerFeedStatusFor
			// above. No routes registered for cityPath (an older controller
			// would not have reached this case at all, and a process mid-boot
			// before registerResidencyRoutes runs looks the same) or no
			// definitive verdict captured yet both reply with nothing, same
			// as an unrecognized command: the one-shot caller (slice 2) takes
			// that as "take the full check", never as a refusal.
			if lease, ok := servedContainmentLease(cityPath); ok {
				writeJSONLine(conn, lease.wire(time.Now()))
			}
		case strings.HasPrefix(line, laneSocketPrefix):
			conn.Write([]byte(laneSocketReply(cityPath, line[len(laneSocketPrefix):]) + "\n")) //nolint:errcheck // best-effort reply
		case line == laneStatusCommand:
			writeJSONLine(conn, conversationLaneStatusFor(cityPath, time.Now()))
		case line == demandReadyStatusCommand:
			writeJSONLine(conn, demandReadyStatusFor(cityPath, time.Now()))
		}
	}
}

func handleSessionCircuitResetSocketCmd(conn net.Conn, cityPath, payload string) {
	var req sessionCircuitResetRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		writeJSONLine(conn, sessionCircuitResetReply{
			Outcome: "failed",
			Error:   fmt.Sprintf("invalid session circuit reset request: %v", err),
		})
		return
	}
	identity := strings.TrimSpace(req.Identity)
	if identity == "" {
		writeJSONLine(conn, sessionCircuitResetReply{
			Outcome: "failed",
			Error:   "identity is required",
		})
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		writeJSONLine(conn, sessionCircuitResetReply{
			Outcome: "failed",
			Error:   "session_id is required; upgrade gc to clear persisted session circuit breaker metadata",
		})
		return
	}
	// This runs inside the controller, so the session bead is read and written
	// through the session store of the runtime this process serves, never the
	// one-shot funnel (see registeredSessionFrontDoor).
	sessFront, err := registeredSessionFrontDoor(cityPath)
	if err != nil {
		writeJSONLine(conn, sessionCircuitResetReply{
			Outcome: "failed",
			Error:   err.Error(),
		})
		return
	}
	if err := resetSessionCircuitBreakerFront(sessFront, sessionID, identity, defaultSessionCircuitBreaker()); err != nil {
		writeJSONLine(conn, sessionCircuitResetReply{
			Outcome: "failed",
			Error:   err.Error(),
		})
		return
	}
	writeJSONLine(conn, sessionCircuitResetReply{Outcome: "ok"})
}

func resetSessionCircuitBreakerState(store beads.Store, sessionID string, identity string, cb *sessionCircuitBreaker) error {
	return resetSessionCircuitBreakerFront(sessionFrontDoor(store), sessionID, identity, cb)
}

// resetSessionCircuitBreakerFront is resetSessionCircuitBreakerState over a
// session front door the caller already resolved.
func resetSessionCircuitBreakerFront(sessFront *sessionpkg.Store, sessionID string, identity string, cb *sessionCircuitBreaker) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return nil
	}
	if cb == nil {
		cb = defaultSessionCircuitBreaker()
	}
	if err := loadPersistedSessionCircuitResetGeneration(sessFront, sessionID, identity, cb); err != nil {
		return err
	}
	initialSnapshot := cb.snapshotIdentity(identity)
	if strings.TrimSpace(sessionID) == "" {
		cb.Reset(identity)
		return nil
	}
	if err := resetAndClearSessionCircuitBreakerState(sessFront, sessionID, identity, cb, initialSnapshot); err != nil {
		return err
	}
	// The second cycle invalidates an OPEN persist that may race through
	// the first clear window. If the second clear fails, restore the pre-reset
	// snapshot so the controller never leaves memory CLOSED while storage still
	// says OPEN. TestResetSessionCircuitBreakerStateClearsRacingOpenPersist
	// guards this from being collapsed into a single reset.
	return resetAndClearSessionCircuitBreakerState(sessFront, sessionID, identity, cb, initialSnapshot)
}

func resetAndClearSessionCircuitBreakerState(sessFront *sessionpkg.Store, sessionID string, identity string, cb *sessionCircuitBreaker, restoreSnapshot sessionCircuitBreakerIdentitySnapshot) error {
	resetGeneration := cb.Reset(identity)
	if err := clearPersistedSessionCircuitBreakerMetadata(sessFront, sessionID, resetGeneration); err != nil {
		cb.restoreIdentity(identity, restoreSnapshot)
		// Restore the pre-reset snapshot rather than the just-reset one so a
		// durable clear failure cannot strand the breaker CLOSED in memory.
		return err
	}
	return nil
}

func resetSessionCircuitBreakerOnController(cityPath, sessionID, identity string) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return nil
	}
	payload, err := json.Marshal(sessionCircuitResetRequest{Identity: identity, SessionID: sessionID})
	if err != nil {
		return fmt.Errorf("encoding session circuit reset request: %w", err)
	}
	resp, err := sendControllerCommand(cityPath, sessionCircuitResetCommandPrefix+string(payload))
	if err != nil {
		return err
	}
	var reply sessionCircuitResetReply
	if err := json.Unmarshal(resp, &reply); err != nil {
		return fmt.Errorf("decoding session circuit reset reply: %w", err)
	}
	if reply.Outcome != "ok" {
		if reply.Error != "" {
			return fmt.Errorf("%s", reply.Error)
		}
		return fmt.Errorf("session circuit reset failed")
	}
	return nil
}

func handleReloadSocketCmd(conn net.Conn, payload string, ch chan reloadRequest) {
	if ch == nil {
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeFailed,
			Error:   "reload control unavailable",
		})
		return
	}

	var wire reloadControlRequest
	if err := json.Unmarshal([]byte(payload), &wire); err != nil {
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeFailed,
			Error:   fmt.Sprintf("invalid reload request: %v", err),
		})
		return
	}

	var timeout time.Duration
	if wire.Wait {
		if wire.Timeout != "" {
			parsed, err := time.ParseDuration(wire.Timeout)
			if err != nil {
				writeJSONLine(conn, reloadControlReply{
					Outcome: reloadOutcomeFailed,
					Error:   fmt.Sprintf("invalid reload timeout %q: %v", wire.Timeout, err),
				})
				return
			}
			timeout = parsed
		}
		if timeout <= 0 {
			writeJSONLine(conn, reloadControlReply{
				Outcome: reloadOutcomeFailed,
				Error:   "reload timeout must be greater than 0",
			})
			return
		}
	}

	totalDeadline := 2*controllerReloadAcceptTimeout + 5*time.Second
	if wire.Wait {
		totalDeadline += timeout
	}
	conn.SetDeadline(time.Now().Add(totalDeadline)) //nolint:errcheck // command-specific override

	req := reloadRequest{
		wait:       wire.Wait,
		timeout:    timeout,
		soft:       wire.Soft,
		acceptedCh: make(chan reloadControlReply, 1),
		doneCh:     make(chan reloadControlReply, 1),
	}

	deadline := time.Now().Add(controllerReloadAcceptTimeout)
	remaining := func() time.Duration {
		d := time.Until(deadline)
		if d < 0 {
			return 0
		}
		return d
	}

	waitFor := func(ch <-chan reloadControlReply, timeout time.Duration) (reloadControlReply, bool) {
		if timeout <= 0 {
			return reloadControlReply{}, false
		}
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case reply := <-ch:
			return reply, true
		case <-timer.C:
			return reloadControlReply{}, false
		}
	}

	acceptTimeout := remaining()
	if acceptTimeout <= 0 {
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeBusy,
			Message: "Reload request could not be accepted because the controller is busy.",
		})
		return
	}
	timer := time.NewTimer(acceptTimeout)
	defer timer.Stop()
	select {
	case ch <- req:
	case <-timer.C:
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeBusy,
			Message: "Reload request could not be accepted because the controller is busy.",
		})
		return
	}

	reply, ok := waitFor(req.acceptedCh, controllerReloadAcceptTimeout)
	if !ok {
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeFailed,
			Message: "Reload request was handed to the controller but was not acknowledged in time.",
		})
		return
	}
	if reply.Outcome != reloadOutcomeAccepted {
		writeJSONLine(conn, reply)
		return
	}
	if !req.wait {
		writeJSONLine(conn, reply)
		return
	}

	finalReply, ok := waitFor(req.doneCh, req.timeout)
	if !ok {
		writeJSONLine(conn, reloadControlReply{
			Outcome: reloadOutcomeTimeout,
			Message: "Reload did not finish before timeout; it may still complete later.",
		})
		return
	}
	writeJSONLine(conn, finalReply)
}

// convergeReplyTimeout bounds how long handleConvergeSocketCmd waits for the
// event loop to reply to an enqueued convergence request. Tests override it.
var convergeReplyTimeout = 60 * time.Second

// handleConvergeSocketCmd parses a convergence JSON request, enqueues it
// to the event loop, and writes the reply back to the connection.
func handleConvergeSocketCmd(conn net.Conn, payload string, ch chan convergenceRequest) {
	var req convergenceRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		writeJSONLine(conn, convergenceReply{Error: fmt.Sprintf("invalid request: %v", err)})
		return
	}
	req.replyCh = make(chan convergenceReply, 1)
	req.canceled = &atomic.Bool{}
	// Send to event loop with a timeout to prevent hanging if the loop is stuck.
	select {
	case ch <- req:
	case <-time.After(30 * time.Second):
		writeJSONLine(conn, convergenceReply{Error: "controller busy (request timeout)"})
		return
	}
	// Wait for reply.
	select {
	case reply := <-req.replyCh:
		writeJSONLine(conn, reply)
	case <-time.After(convergeReplyTimeout):
		// Mark the request abandoned so the event loop skips it instead of
		// running it behind this caller's back once its tick ends — the
		// enqueued copy shares this pointer, so the Store is visible to
		// whichever goroutine dequeues it (gastownhall/gascity#8387).
		req.canceled.Store(true)
		writeJSONLine(conn, convergenceReply{Error: "controller did not respond in time"})
	}
}

// writeJSONLine marshals v as JSON and writes it as a single line to w.
func writeJSONLine(w net.Conn, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	data = append(data, '\n')
	w.Write(data) //nolint:errcheck // best-effort
}

// sendControllerCommand sends a command string to controller.sock and
// returns the raw response bytes. Used by CLI commands that need to
// route through the controller.
func sendControllerCommand(cityPath, command string) ([]byte, error) {
	return sendControllerCommandWithReadTimeout(cityPath, command, 95*time.Second)
}

func sendControllerCommandWithReadTimeout(cityPath, command string, readTimeout time.Duration) ([]byte, error) {
	return sendControllerCommandWithTimeouts(cityPath, command, 2*time.Second, 5*time.Second, readTimeout)
}

func sendControllerCommandWithTimeouts(cityPath, command string, dialTimeout, writeTimeout, readTimeout time.Duration) ([]byte, error) {
	sockPath := controllerSocketPath(cityPath)
	conn, err := localsocket.Dial(sockPath, dialTimeout)
	if err != nil {
		return nil, controllerCommandError{
			op:          "connecting to controller",
			err:         fmt.Errorf("%w (is the controller running?)", err),
			unavailable: true,
		}
	}
	defer conn.Close()                                  //nolint:errcheck
	conn.SetWriteDeadline(time.Now().Add(writeTimeout)) //nolint:errcheck
	conn.SetReadDeadline(time.Now().Add(readTimeout))   //nolint:errcheck
	if _, err := conn.Write([]byte(command + "\n")); err != nil {
		return nil, fmt.Errorf("sending command: %w", err)
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return nil, controllerCommandError{
				op:           "reading response",
				err:          err,
				unresponsive: true,
			}
		}
		return nil, controllerCommandError{
			op:           "reading response",
			err:          io.ErrUnexpectedEOF,
			unresponsive: true,
		}
	}
	return []byte(strings.TrimSpace(scanner.Text())), nil
}

// controllerAlive checks whether a controller is running by connecting
// to the controller.sock and sending a "ping". Returns the PID if alive,
// or 0 if not reachable.
func controllerAlive(cityPath string) int {
	resp, err := sendControllerCommandWithTimeouts(cityPath, "ping", 500*time.Millisecond, 500*time.Millisecond, 2*time.Second)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(resp)))
	if err != nil {
		return 0
	}
	return pid
}

// probeControllerIdentity asks the serving controller process how it is
// hosted. The separate command keeps the legacy numeric ping response stable
// for older gc clients. When talking to an older controller that does not
// support identity, it falls back to ping for liveness and leaves HostingMode
// unknown so callers cannot accidentally label an inferred role as fact.
func probeControllerIdentity(cityPath string) controllerIdentityReply {
	resp, err := sendControllerCommandWithTimeouts(cityPath, controllerIdentityCommand, 500*time.Millisecond, 500*time.Millisecond, 2*time.Second)
	if err == nil {
		var identity controllerIdentityReply
		if json.Unmarshal(resp, &identity) == nil && identity.PID > 0 && identity.HostingMode.known() {
			return identity
		}
	}
	return controllerIdentityReply{PID: controllerAlive(cityPath)}
}

// defaultConfigDebounce is the coalesce window for filesystem events. Multiple
// events within this window (vim atomic saves, git checkouts) produce a
// single dirty signal. Callers pass a different window to watchConfigTargets
// (tests use a short one); a zero window selects this default.
const defaultConfigDebounce = 200 * time.Millisecond

// watchConfigTargets starts an fsnotify watcher on the given config paths and
// sets dirty to true after a debounce window. Config source directories are
// watched shallowly to handle vim/emacs rename-swap atomic saves; pack and
// convention roots are watched recursively because fsnotify is non-recursive.
// Returns a cleanup function. If the watcher cannot be created, returns a
// no-op cleanup (degraded to tick-only, no file watching).
type configWatchRegistrar struct {
	watcher        *fsnotify.Watcher
	stderr         io.Writer
	mu             sync.Mutex
	recursiveRoots map[string]struct{}
	discoveryRoots map[string]struct{}
}

func newConfigWatchRegistrar(watcher *fsnotify.Watcher, stderr io.Writer) *configWatchRegistrar {
	return &configWatchRegistrar{
		watcher:        watcher,
		stderr:         stderr,
		recursiveRoots: make(map[string]struct{}),
		discoveryRoots: make(map[string]struct{}),
	}
}

func (r *configWatchRegistrar) addPath(root string, recursive bool, done <-chan struct{}) bool {
	select {
	case <-done:
		return false
	default:
	}
	info, err := os.Stat(root)
	if err != nil {
		fmt.Fprintf(r.stderr, "config watcher: cannot stat %s: %v\n", root, err) //nolint:errcheck // best-effort stderr
		return false
	}
	if !r.addOne(root, done) {
		return false
	}
	if !info.IsDir() {
		return true
	}
	if !recursive {
		return true
	}
	walkRoot := root
	// canonical-path-exception: existence/resolvability only, not comparison
	// preparation. This resolves root so WalkDir can descend into a
	// symlinked root directory at all; the actual identity comparison below
	// (samePath(path, root)) already normalizes both sides independently of
	// walkRoot's resolution state.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		walkRoot = resolved
	}
	walkErr := filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, walkErr error) error {
		select {
		case <-done:
			return filepath.SkipAll
		default:
		}
		if walkErr != nil {
			fmt.Fprintf(r.stderr, "config watcher: walk %s: %v\n", path, walkErr) //nolint:errcheck // best-effort stderr
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if samePath(path, root) {
			return nil
		}
		if path != root && shouldIgnoreConfigWatchEvent(path) {
			return filepath.SkipDir
		}
		r.addOne(path, done)
		return nil
	})
	if walkErr != nil {
		fmt.Fprintf(r.stderr, "config watcher: walk %s: %v\n", walkRoot, walkErr) //nolint:errcheck // best-effort stderr
	}
	return true
}

func (r *configWatchRegistrar) addOne(path string, done <-chan struct{}) bool {
	select {
	case <-done:
		return false
	default:
	}
	if err := r.watcher.Add(path); err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			fmt.Fprintf(r.stderr, "config watcher: cannot watch %s: inotify watch limit reached; increase fs.inotify.max_user_watches or reduce watched pack size: %v\n", path, err) //nolint:errcheck // best-effort stderr
			return false
		}
		fmt.Fprintf(r.stderr, "config watcher: cannot watch %s: %v\n", path, err) //nolint:errcheck // best-effort stderr
		return false
	}
	return true
}

func (r *configWatchRegistrar) markRecursiveRoot(root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recursiveRoots[normalizePathForCompare(root)] = struct{}{}
}

func (r *configWatchRegistrar) unmarkRecursiveRoot(root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.recursiveRoots, normalizePathForCompare(root))
}

func (r *configWatchRegistrar) markDiscoveryRoot(root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.discoveryRoots[normalizePathForCompare(root)] = struct{}{}
}

func (r *configWatchRegistrar) watchesRecursively(path string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for root := range r.recursiveRoots {
		if pathIsWithin(root, path) {
			return true
		}
	}
	return false
}

func (r *configWatchRegistrar) isConventionRootCreate(path string) bool {
	parent := filepath.Dir(path)
	base := filepath.Base(filepath.Clean(path))
	if !isConventionDiscoveryDirName(base) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for root := range r.discoveryRoots {
		if samePath(root, parent) {
			return true
		}
	}
	return false
}

func pathIsWithin(root, path string) bool {
	return pathutil.PathWithin(root, path)
}

func isConventionDiscoveryDirName(base string) bool {
	for _, name := range config.ConventionDiscoveryDirNames() {
		if base == name {
			return true
		}
	}
	return false
}

func watchConfigTargets(targets []config.WatchTarget, debounceDelay time.Duration, dirty *atomic.Bool, wake *controllerWake, stderr io.Writer) func() {
	if debounceDelay <= 0 {
		debounceDelay = defaultConfigDebounce
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		fmt.Fprintf(stderr, "gc start: config watcher: %v (reload on tick only)\n", err) //nolint:errcheck // best-effort stderr
		return func() {}
	}
	registrar := newConfigWatchRegistrar(watcher, stderr)

	markDirty := func() {
		dirty.Store(true)
		wake.WakeMaintenance()
	}

	done := make(chan struct{})
	eventLoopDone := make(chan struct{})
	var registrationWG sync.WaitGroup
	var enqueueMu sync.Mutex
	enqueueRecursiveWatch := func(root string, trackRoot bool) {
		enqueueMu.Lock()
		select {
		case <-done:
			enqueueMu.Unlock()
			return
		default:
		}
		if trackRoot {
			registrar.markRecursiveRoot(root)
		}
		registrationWG.Add(1)
		enqueueMu.Unlock()
		go func() {
			defer registrationWG.Done()
			if ok := registrar.addPath(root, true, done); !ok && trackRoot {
				registrar.unmarkRecursiveRoot(root)
			}
		}()
	}

	// fsnotify is non-recursive. Watch config source directories shallowly,
	// but recurse through pack and convention roots where config-bearing
	// files live below pre-existing subdirectories. Regression guard:
	// gastownhall/gascity#780.
	for _, target := range targets {
		if target.DiscoverConventions {
			registrar.markDiscoveryRoot(target.Path)
		}
		if target.Recursive {
			registrar.markRecursiveRoot(target.Path)
		}
		if ok := registrar.addPath(target.Path, target.Recursive, done); !ok && target.Recursive {
			registrar.unmarkRecursiveRoot(target.Path)
		}
	}
	go func() {
		defer close(eventLoopDone)
		var debounce *time.Timer
		defer func() {
			if debounce != nil {
				debounce.Stop()
			}
		}()
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if shouldIgnoreConfigWatchEvent(event.Name) {
					continue
				}
				if event.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
					if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
						// Convention roots may appear after startup, and nested
						// dirs inside recursive roots may be pre-populated. Queue
						// the walk so fsnotify consumption stays fast.
						if registrar.isConventionRootCreate(event.Name) {
							enqueueRecursiveWatch(event.Name, true)
						} else if registrar.watchesRecursively(event.Name) {
							enqueueRecursiveWatch(event.Name, false)
						}
					}
				}
				// Debounce: reset timer on each event, fire after quiet period.
				if debounce != nil {
					debounce.Stop()
				}
				debounce = time.AfterFunc(debounceDelay, func() {
					markDirty()
				})
			case _, ok := <-watcher.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	var cleanupOnce sync.Once
	return func() {
		cleanupOnce.Do(func() {
			enqueueMu.Lock()
			close(done)
			enqueueMu.Unlock()
			registrationWG.Wait()
			watcher.Close() //nolint:errcheck // best-effort cleanup
			<-eventLoopDone
		})
	}
}

// ignoredConfigWatchDirs are directory names that never carry configuration
// and are skipped at any depth, both when registering recursive watches
// (configWatchRegistrar.addPath) and when classifying events.
//
// .gc and .beads are runtime state. .git, node_modules and __pycache__ are
// the ecosystem trees every other pack-tree walk already skips
// (config.isIgnoredPackRuntimePath, the cmd_lint walk): watching them
// registers thousands of descriptors that carry no config, and — because a
// watch event marks the config dirty — turns an ordinary commit, fetch or
// dependency install inside a watched repo into a full config reload plus a
// watcher restart. gastownhall/gascity#2954 removed node_modules from pack
// content hashing (#3063); the watch walk kept descending into it.
var ignoredConfigWatchDirs = map[string]struct{}{
	".gc":          {},
	".beads":       {},
	".git":         {},
	"node_modules": {},
	"__pycache__":  {},
}

func shouldIgnoreConfigWatchEvent(path string) bool {
	clean := filepath.Clean(path)
	if clean == "" || clean == "." {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(clean), "/") {
		if _, ok := ignoredConfigWatchDirs[part]; ok {
			return true
		}
	}
	return false
}

// reloadResult holds the result of a config reload attempt.
type reloadResult struct {
	Cfg      *config.City
	Prov     *config.Provenance
	Revision string
	Warnings []string
}

type reloadWarningError struct {
	err      error
	warnings []string
}

func (e reloadWarningError) Error() string {
	return e.err.Error()
}

func (e reloadWarningError) Unwrap() error {
	return e.err
}

func (e reloadWarningError) ReloadWarnings() []string {
	return append([]string(nil), e.warnings...)
}

type reloadWarningCarrier interface {
	ReloadWarnings() []string
}

const reloadStrictWarningHint = "use --no-strict to disable strict checking"

func reloadWarningsFromError(err error) []string {
	var carrier reloadWarningCarrier
	if errors.As(err, &carrier) {
		return carrier.ReloadWarnings()
	}
	return nil
}

// tryReloadConfig attempts to reload city.toml with includes and patches.
// Returns the new config, provenance, revision, and load warnings on success,
// or an error on failure. Some failures after composition also return warning
// metadata via the result and error. Alias-only, unsupported-key, and
// deprecation warnings stay soft; composition collisions and mixed
// canonical/compat default tables stay strict-fatal unless --no-strict
// disables the gate.
func tryReloadConfig(tomlPath, lockedWorkspaceName, cityRoot string) (*reloadResult, error) {
	if err := ensureLegacyNamedPacksCached(cityRoot); err != nil {
		return nil, fmt.Errorf("fetching packs: %w", err)
	}
	// Re-materialize any bundled pack synthetic caches that were written by a
	// different binary version. The config loader's strict content-hash check
	// rejects caches whose hash was produced by a binary whose embedded pack
	// content differs from the running controller (e.g., after "gc import install"
	// runs with a newer on-disk binary). EnsureBundledPacksCurrent repairs stale
	// caches from the running binary's embedded packs before the loader validates.
	if err := packman.EnsureBundledPacksCurrent(cityRoot); err != nil {
		return nil, fmt.Errorf("refreshing bundled pack caches: %w", err)
	}

	if err := ensureBuiltinPacksForConfigLoad(fsys.OSFS{}, tomlPath, resolveLoadCityConfigWarningWriter()); err != nil {
		return nil, err
	}
	newCfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath, extraConfigFiles...)
	if err != nil {
		return nil, fmt.Errorf("parsing city.toml: %w", err)
	}
	applyFeatureFlags(newCfg)
	reloadWarnings := append([]string(nil), prov.Warnings...)
	resultWithWarnings := func(warnings []string) *reloadResult {
		return &reloadResult{
			Cfg:      newCfg,
			Prov:     prov,
			Warnings: append([]string(nil), warnings...),
		}
	}
	failWithWarnings := func(err error) (*reloadResult, error) {
		if len(reloadWarnings) == 0 {
			return nil, err
		}
		return resultWithWarnings(reloadWarnings), reloadWarningError{
			err:      err,
			warnings: reloadWarnings,
		}
	}
	fatalWarnings, _ := splitStrictConfigWarnings(reloadWarnings)
	if strictMode && len(fatalWarnings) > 0 {
		warnings := append(append([]string(nil), reloadWarnings...), reloadStrictWarningHint)
		result := resultWithWarnings(warnings)
		return result, reloadWarningError{
			err:      fmt.Errorf("strict mode: %d collision warning(s)", len(fatalWarnings)),
			warnings: warnings,
		}
	}
	if err := config.ValidateAgents(newCfg.Agents); err != nil {
		return failWithWarnings(fmt.Errorf("validating agents: %w", err))
	}
	if err := config.ValidateServices(newCfg.Services); err != nil {
		return failWithWarnings(fmt.Errorf("validating services: %w", err))
	}
	if err := config.ValidateWebhooks(newCfg.Webhooks); err != nil {
		return failWithWarnings(fmt.Errorf("validating webhooks: %w", err))
	}
	if err := workspacesvc.ValidateRuntimeSupport(newCfg.Services); err != nil {
		return failWithWarnings(fmt.Errorf("validating services: %w", err))
	}
	if err := validatePackRuntimeRegistrations(newCfg); err != nil {
		return failWithWarnings(fmt.Errorf("validating pack runtimes: %w", err))
	}
	// Refuse, not warn: a running city must not adopt a rig layout that
	// start and the supervisor would refuse on the next restart.
	if err := config.ValidateRigFederationLayout(cityRoot, newCfg); err != nil {
		return failWithWarnings(fmt.Errorf("validating rigs: %w", err))
	}
	newName := loadedCityName(newCfg, filepath.Dir(tomlPath))
	if newName != lockedWorkspaceName {
		return failWithWarnings(fmt.Errorf("workspace.name changed from %q to %q (restart controller to apply)", lockedWorkspaceName, newName))
	}
	// Every reload, changed or not, repeats that a guarded rig is not
	// protected by this build.
	for _, w := range config.RigFederationWarnings(newCfg.Rigs) {
		reloadWarnings = append(reloadWarnings, "config reload: "+w)
	}
	rev := config.Revision(fsys.OSFS{}, prov, newCfg, cityRoot)
	return &reloadResult{Cfg: newCfg, Prov: prov, Revision: rev, Warnings: reloadWarnings}, nil
}

// gracefulStopAll performs two-pass graceful shutdown:
//  1. Send Interrupt (Ctrl-C) to all sessions
//  2. Wait shutdown_timeout
//  3. Stop (force-kill) any survivors
//
// It is the compatibility wrapper direct tests call; the stop paths call
// gracefulStopAllWithForceSignal.
func gracefulStopAll(
	names []string,
	sp runtime.Provider,
	timeout time.Duration,
	rec events.Recorder,
	cfg *config.City,
	store beads.SessionStore,
	stdout, stderr io.Writer,
) {
	gracefulStopAllWithForceSignal(names, nil, sp, timeout, rec, cfg, store, stdout, stderr, nil)
}

// gracefulStopAllWithForceSignal is gracefulStopAll that a force stop can cut
// short. knownUnlisted holds names the caller's own per-name probe already found
// running (or could not rule out) that the runtime inventory did not list.
// They are read per name without probing them again before the interrupt; on
// a remote runtime every probe is a round trip. Nil when the caller probed
// nothing.
func gracefulStopAllWithForceSignal(
	names []string,
	knownUnlisted map[string]bool,
	sp runtime.Provider,
	timeout time.Duration,
	rec events.Recorder,
	cfg *config.City,
	store beads.SessionStore,
	stdout, stderr io.Writer,
	forceStopRequested func() bool,
) {
	if timeout <= 0 || len(names) == 0 || stopForceRequested(forceStopRequested) {
		// Immediate kill (no grace period).
		stopTargetsBounded(stopTargetsForNames(names, cfg, store.Store, stderr), cfg, store.Store, sp, rec, "gc", stdout, stderr)
		return
	}
	targets := stopTargetsForNames(names, cfg, store.Store, stderr)
	targetByName := make(map[string]stopTarget, len(targets))
	for _, target := range targets {
		targetByName[target.name] = target
	}
	// A name the runtime inventory does not list but a per-name probe does not
	// rule out is one the list cannot see (an exec pack whose list-running is
	// unsupported answers an empty inventory). Read its liveness per name below:
	// trusting the list would read it as exited at once, cut the grace window
	// short and stop it outside the worker boundary as "exited gracefully".
	unlisted := unlistedSessionSet(sp, names, knownUnlisted)

	// Pass 1: interrupt all in a single bounded broadcast wave.
	// This is intentionally flat: interrupts are a best-effort graceful hint,
	// while pass 2 keeps reverse dependency ordering for any survivors.
	// The configured timeout is the post-dispatch grace window; dispatch
	// latency is intentionally outside that budget so every interrupted
	// session still gets the full graceful-exit wait once nudged.
	sent := interruptTargetsBoundedWithForceSignal(targets, cfg, store.Store, sp, stderr, forceStopRequested)
	fmt.Fprintf(stdout, "Sent interrupt to %d/%d agent(s), waiting %s...\n", //nolint:errcheck // best-effort stdout
		sent, len(names), timeout)

	// Poll until all agents exit or timeout expires (avoid sleeping full duration).
	pollInterval := 500 * time.Millisecond
	if forceStopRequested != nil {
		pollInterval = 50 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if stopForceRequested(forceStopRequested) {
			break
		}
		var allExited bool
		if runningSet, ok := runningSessionSet(sp, names); ok {
			allExited = len(runningSet) == 0 && namesObservedExited(sp, setKeys(unlisted), deadline)
		} else {
			// An unknown state is not an exit: keep waiting out the grace
			// window rather than cutting it short on a failed observation.
			allExited = namesObservedExited(sp, names, deadline)
		}
		if allExited {
			break
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		if remaining < pollInterval {
			time.Sleep(remaining)
		} else {
			time.Sleep(pollInterval)
		}
	}

	// Pass 2: kill survivors.
	var survivors []string
	runningSet, listed := runningSessionSet(sp, names)
	// Names the list cannot vouch for (all of them when it failed) are read
	// per name, in one bounded parallel wave.
	var toProbe []string
	for _, name := range names {
		if !listed || unlisted[name] {
			toProbe = append(toProbe, name)
		}
	}
	probed := probeNamesRunning(sp, toProbe, defaultMaxParallelInterrupts)
	for _, name := range names {
		running := false
		var observeErr error
		if p, ok := probed[name]; ok {
			running, observeErr = p.running, p.err
		} else {
			running = runningSet[name]
		}
		if observeErr != nil {
			// The state is unknown, not exited: still stop it, but neither
			// claim a graceful exit nor record a SessionStopped we cannot
			// vouch for. A stopped city-stop session is still parked asleep.
			if err := sp.Stop(name); err != nil && !runtime.IsSessionGone(err) {
				fmt.Fprintf(stderr, "stopping agent '%s' in unknown state: %v\n", name, err) //nolint:errcheck // best-effort stderr
			} else if target, ok := targetByName[name]; ok && cityStopSessionMarked(store.Store, target.sessionID) {
				markCityStopSessionAsAsleep(sessionFrontDoor(store.Store), target.sessionID, stderr)
			}
			fmt.Fprintf(stdout, "Agent '%s' state unknown (%v); stop requested\n", name, observeErr) //nolint:errcheck // best-effort stdout
			continue
		}
		if !running {
			if err := sp.Stop(name); err != nil && !runtime.IsSessionGone(err) {
				fmt.Fprintf(stderr, "cleaning exited agent '%s': %v\n", name, err) //nolint:errcheck // best-effort stderr
			}
			fmt.Fprintf(stdout, "Agent '%s' exited gracefully\n", name) //nolint:errcheck // best-effort stdout
			subject := name
			// SessionLifecyclePayload.SessionID is contractually "always
			// present" — when the targetByName lookup misses (or the
			// bead's ID couldn't be filled) we fall back to the loop
			// variable, which is the session_name. ResolveSessionID
			// canonicalizes session_name → bead ID for any consumer.
			sessionID := name
			var template, agentIdentity string
			if target, ok := targetByName[name]; ok {
				if target.subject != "" {
					subject = target.subject
				}
				if target.sessionID != "" {
					sessionID = target.sessionID
				}
				template = target.template
				agentIdentity = target.agentName
				if cityStopSessionMarked(store.Store, target.sessionID) {
					markCityStopSessionAsAsleep(sessionFrontDoor(store.Store), target.sessionID, stderr)
				}
			}
			rec.Record(events.Event{
				Type: events.SessionStopped, Actor: "gc", Subject: subject,
				Payload: api.SessionLifecyclePayloadJSON(sessionID, template, "exited gracefully"),
			})
			telemetry.RecordAgentStop(context.Background(), name, firstNonEmptyGCString(agentIdentity, template), "graceful-exit", nil)
			continue
		}
		survivors = append(survivors, name)
	}
	stopTargetsBounded(filterStopTargets(targets, survivors), cfg, store.Store, sp, rec, "gc", stdout, stderr)
}

func stopForceRequested(forceStopRequested func() bool) bool {
	return forceStopRequested != nil && forceStopRequested()
}

// stopProbeRunning is the per-name liveness read for a name the runtime
// inventory did not list. It is the bare provider liveness observation, one
// provider op on a remote runtime (the worker observation also reads
// metadata, attachment and activity, several round trips each), and it
// reports a failed probe as an error wherever the provider can tell one
// (runtime.LivenessObserverWithError); elsewhere it is the bool IsRunning.
func stopProbeRunning(sp runtime.Provider, name string) (bool, error) {
	obs, err := runtime.ObserveLivenessWithError(sp, name, nil)
	return obs.Running, err
}

// unlistedSessionSet returns the names that a complete runtime inventory does
// not list but that a per-name probe reports running or cannot rule out,
// together with known, the names the caller's own probe already found so
// (they are not probed again). When the inventory is incomplete it returns
// every name, unprobed: that listing vouches for none of them, and a later
// one that answers blind would read them all as exited, so each later read
// of them is per name. Nil when the inventory lists every name, or when the
// provider attests its listing complete (runtime.ListRunningAttested): a
// name an attested list does not show is gone, and probing it would only
// add a round trip per name, or a timeout per name on a wedged server.
func unlistedSessionSet(sp runtime.Provider, names []string, known map[string]bool) map[string]bool {
	if runtime.ListRunningAttested(sp) {
		return nil
	}
	runningSet, ok := runningSessionSet(sp, names)
	if !ok {
		return setOf(names)
	}
	var unlisted map[string]bool
	add := func(name string) {
		if unlisted == nil {
			unlisted = make(map[string]bool)
		}
		unlisted[name] = true
	}
	var toProbe []string
	for _, name := range names {
		switch {
		case known[name]:
			add(name)
		case !runningSet[name]:
			toProbe = append(toProbe, name)
		}
	}
	for name, p := range probeNamesRunning(sp, toProbe, defaultMaxParallelInterrupts) {
		if p.err != nil || p.running {
			add(name)
		}
	}
	return unlisted
}

// namesObservedExited reports whether a per-name probe sees every name
// exited. An unknown state is not an exit. It probes one name at a time and
// stops at the first that is not exited: the grace-window poll asks this
// every 500 ms, and while agents are still up one probe answers it. It
// begins no probe once deadline (the end of the grace window) has passed,
// and a walk cut short there is not an exit, so a backend that answers
// slowly overruns the window by at most the one probe in flight.
func namesObservedExited(sp runtime.Provider, names []string, deadline time.Time) bool {
	for _, name := range names {
		if !time.Now().Before(deadline) {
			return false
		}
		if running, err := stopProbeRunning(sp, name); err != nil || running {
			return false
		}
	}
	return true
}

// stopProbe is one stopProbeRunning answer.
type stopProbe struct {
	running bool
	err     error
}

// probeNamesRunning reads stopProbeRunning for each name, at most parallel
// at a time: on a remote runtime every probe is a round trip, and a stop that
// probed one name at a time would outlast the caller's wait on a city of any
// size. Every name is probed; a forced stop does not cut this short, because
// a name left unprobed is a session left running past a stop that reports
// success. The callers bound the cost with the width instead.
func probeNamesRunning(sp runtime.Provider, names []string, parallel int) map[string]stopProbe {
	if len(names) == 0 {
		return nil
	}
	if parallel < 1 {
		parallel = 1
	}
	results := make([]stopProbe, len(names))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, name := range names {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			running, err := stopProbeRunning(sp, name)
			results[i] = stopProbe{running: running, err: err}
		}()
	}
	wg.Wait()
	out := make(map[string]stopProbe, len(names))
	for i, name := range names {
		out[name] = results[i]
	}
	return out
}

// storeSweepMaxParallelProbes is how many of the city's recorded sessions a
// stop probes at once (storeRecordedRunningOutside, and the standalone stop's
// check of rows left creating). It is wider than the interrupt wave
// (defaultMaxParallelInterrupts): these probes only read, and on a runtime
// whose backend hangs each one waits out the provider's whole op timeout (30 s
// on an exec pack), so a narrow wave would add one op timeout per wave to
// every stop, forced or not. At this width a city of up to this many recorded
// rows pays about one op timeout.
const storeSweepMaxParallelProbes = 64

// setKeys returns the members of set.
func setKeys(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	return keys
}

func runningSessionSet(sp runtime.Provider, names []string) (map[string]bool, bool) {
	running, err := sp.ListRunning("")
	if runtime.IsPartialListError(err) {
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	if len(names) == 0 {
		return map[string]bool{}, true
	}
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	result := make(map[string]bool, len(names))
	for _, name := range running {
		if wanted[name] {
			result[name] = true
		}
	}
	return result, true
}

// controllerLoop is a compatibility shim that wraps CityRuntime.run().
// Tests and runController use this entry point to preserve the existing
// call signature during the Phase 0 extraction. It will be removed once
// callers migrate to CityRuntime directly.
//
//nolint:unparam // compatibility shim — many params are nil in tests but varied in runController
func controllerLoop(
	ctx context.Context,
	interval time.Duration, // overrides cfg patrol interval when non-zero (used by tests)
	configDebounce time.Duration, // overrides the config-watch coalesce window when non-zero (used by tests)
	cfg *config.City,
	cityName string,
	tomlPath string,
	watchTargets []config.WatchTarget,
	buildFn func(*config.City, runtime.Provider, beads.Store) DesiredStateResult,
	sp runtime.Provider,
	dops drainOps,
	ct crashTracker,
	it idleTracker,
	wg wispGC,
	od orderDispatcher,
	rec events.Recorder,
	poolSessions map[string]time.Duration,
	poolDeathHandlers map[string]poolDeathInfo,
	suspendedNames map[string]bool,
	cs *controllerState, // nil when API disabled
	stdout, stderr io.Writer,
) {
	var cityPath string
	if tomlPath != "" {
		cityPath = filepath.Dir(tomlPath)
	}
	// Allow callers (tests) to override the patrol interval without
	// mutating the caller's config.
	loopCfg := cfg
	if interval > 0 {
		cfgCopy := *cfg
		cfgCopy.Daemon.PatrolInterval = interval.String()
		loopCfg = &cfgCopy
	}
	cr := &CityRuntime{
		bootCityStore:       bootCityStoreFor(cityPath),
		cityPath:            cityPath,
		cityName:            cityName,
		tomlPath:            tomlPath,
		watchTargets:        watchTargets,
		configDebounce:      configDebounce,
		cfg:                 loopCfg,
		sp:                  sp,
		buildFn:             buildFn,
		dops:                dops,
		ct:                  ct,
		it:                  it,
		wg:                  wg,
		od:                  od,
		rec:                 rec,
		cs:                  cs,
		poolSessions:        poolSessions,
		suspendedNames:      suspendedNames,
		pokeCh:              make(chan struct{}, 1),
		controlDispatcherCh: make(chan struct{}, 1),
		logPrefix:           "gc start",
		stdout:              stdout,
		stderr:              stderr,
	}
	cr.initWake(nil)
	cr.publishPoolDeathHandlers(poolDeathHandlers)
	cr.setControllerState(cs)
	cr.run(ctx)
}

// shortRev returns the first 12 characters of a revision hash.
func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// configReloadSummary returns a human-readable summary of what changed
// between config reloads.
func configReloadSummary(oldAgents, oldRigs, newAgents, newRigs int) string {
	var parts []string
	switch {
	case newAgents > oldAgents:
		parts = append(parts, fmt.Sprintf("%d agents (+%d)", newAgents, newAgents-oldAgents))
	case newAgents < oldAgents:
		parts = append(parts, fmt.Sprintf("%d agents (-%d)", newAgents, oldAgents-newAgents))
	default:
		parts = append(parts, fmt.Sprintf("%d agents", newAgents))
	}
	switch {
	case newRigs > oldRigs:
		parts = append(parts, fmt.Sprintf("%d rigs (+%d)", newRigs, newRigs-oldRigs))
	case newRigs < oldRigs:
		parts = append(parts, fmt.Sprintf("%d rigs (-%d)", newRigs, oldRigs-newRigs))
	default:
		parts = append(parts, fmt.Sprintf("%d rigs", newRigs))
	}
	return strings.Join(parts, ", ")
}

// runController runs the persistent controller loop. It holds the controller
// lock, opens a control socket, runs the reconciliation loop, and on shutdown
// stops all agents. Returns an exit code. initialWatchTargets is the set of
// paths to watch for config changes (from initial provenance); configDebounce
// is their coalesce window, zero selecting defaultConfigDebounce.
//
// heldLock is the controller lock when the caller already took it (gc start
// --foreground does, before it starts the bead-store provider); the caller
// keeps ownership and releases it after this returns. When heldLock is nil,
// runController acquires the lock itself and releases it last.
func runController(
	cityPath string,
	heldLock *os.File,
	tomlPath string,
	cfg *config.City,
	configRev string,
	buildFn func(*config.City, runtime.Provider, beads.Store) DesiredStateResult,
	buildFnWithSessionBeads func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult,
	sp runtime.Provider,
	dops drainOps,
	poolSessions map[string]time.Duration,
	poolDeathHandlers map[string]poolDeathInfo,
	initialWatchTargets []config.WatchTarget,
	configDebounce time.Duration,
	rec events.Recorder,
	eventProv events.Provider,
	stdout, stderr io.Writer,
) int {
	markProgramShadowLongLived()
	if heldLock == nil {
		lock, err := acquireControllerLock(cityPath)
		if err != nil {
			fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		defer lock.Close() //nolint:errcheck // best-effort cleanup
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Signal handler: SIGINT/SIGTERM → cancel.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		cancel()
	}()

	// doStartStandalone already refused an inadmissible mode before any init;
	// this latch is the one whose mode the runtime runs.
	wiring, wiringErr := newStandaloneControllerWiring(cityPath, cfg, rec, stderr)
	if wiringErr != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", wiringErr) //nolint:errcheck // best-effort stderr
		return 1
	}

	sockPath := controllerSocketPath(cityPath)
	forceShutdown := &atomic.Bool{}
	lis, err := startControllerSocket(cityPath, controllerHostingStandalone, cancel, forceShutdown, wiring.configDirty, wiring.reloadReqCh, wiring.convergenceReqCh, wiring.wake)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	defer lis.Close()         //nolint:errcheck // best-effort cleanup
	defer os.Remove(sockPath) //nolint:errcheck // best-effort cleanup

	// Generate and write the controller token for convergence loop ACL.
	// The token is written to .gc/controller.token and kept in memory only.
	// It is NOT set in os.Environ() to prevent leaking to child processes
	// (exec scripts, git commands, order hooks). Future waves that need
	// the token from controller code use convergence.ReadToken() or pass it
	// explicitly through function parameters.
	controllerToken, err := convergence.GenerateToken()
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	_ = controllerToken // available for future waves via function parameters
	if err := convergence.WriteToken(cityPath, controllerToken); err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	defer convergence.RemoveToken(cityPath) //nolint:errcheck // best-effort cleanup

	cityName := loadedCityName(cfg, cityPath)
	cr, err := newCityRuntime(wiring.runtimeParams(CityRuntimeParams{
		CityPath:                cityPath,
		CityName:                cityName,
		TomlPath:                tomlPath,
		WatchTargets:            initialWatchTargets,
		ConfigRev:               configRev,
		ConfigDebounce:          configDebounce,
		Cfg:                     cfg,
		SP:                      sp,
		Publication:             supervisor.PublicationConfig{},
		BuildFn:                 buildFn,
		BuildFnWithSessionBeads: buildFnWithSessionBeads,
		Dops:                    dops,
		Rec:                     rec,
		PoolSessions:            poolSessions,
		PoolDeathHandlers:       poolDeathHandlers,
		ForceStopShutdown:       forceShutdown,
		Stdout:                  stdout,
		Stderr:                  stderr,
	}))
	if err != nil {
		fmt.Fprintf(stderr, "gc start: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Recorded only once the runtime exists, as the supervisor does: building it
	// built the order dispatcher, which read the event head its never-run event
	// orders start from, so an order on controller.started sees this one.
	rec.Record(events.Event{Type: events.ControllerStarted, Actor: "gc"})
	telemetry.RecordControllerLifecycle(context.Background(), "started")
	fmt.Fprintln(stdout, "Controller started.") //nolint:errcheck // best-effort stdout
	warnBdInventoryAtControllerStart(cityPath, cfg, rec)

	// Install controller-managed bead stores even when the HTTP API is
	// disabled. Standalone runtime still needs cached city/rig stores for
	// session-bead sync and rig-scoped wake decisions. This also puts the
	// binding's CachingStore into the routes, so it runs before the routes are
	// published below.
	cs := newControllerStateWithRoutes(ctx, cr.storageRoutes, cfg, sp, eventProv, cityName, cityPath)

	// This process is the city's controller — the lock above says so — so its
	// opened binding is the residency answer the assigned-work spine reads.
	// Registered here rather than inside newCityRuntime because the supervisor
	// path constructs a runtime before it knows whether it holds the lock.
	// The work-store accessor is registered as a FUNC, not a value: the
	// controllerState that owns the cached city store is installed a few
	// statements below, so capturing the store here would capture a nil and the
	// census would silently fall back to its leading (binding) store.
	registerResidencyRoutes(cityPath, cr.storageRoutes, cr.cityBeadStore)
	cs.ct = cr.crashTrack()
	wireControllerWakeSignals(cs, wiring.wake)
	cs.configDirty = wiring.configDirty
	cs.services = cr.svc
	cs.emergencyCh = make(chan emergency.Record, 64)
	cr.setControllerState(cs)

	// One-time startup hygiene: release stale runtime name claims held by
	// closed configured named-session beads so on-demand respawn is not blocked
	// by pre-fix legacy entries inherited across a restart (ga-n2d Gap C).
	// Best-effort — a sweep failure must never block startup, and the lazy
	// reclaim path still releases such claims when the configured identity
	// reclaims its name.
	if released, err := releaseStaleNameClaimsAtStartup(cs, cfg, cityName); err != nil {
		fmt.Fprintf(stderr, "controller: stale name-claim sweep: %v\n", err) //nolint:errcheck // best-effort stderr
	} else if released > 0 {
		fmt.Fprintf(stderr, "controller: released %d stale configured name claim(s) at startup\n", released) //nolint:errcheck // best-effort stderr
	}

	cs.startBeadEventWatcher(ctx)
	cs.startAutocloseSweep(ctx)
	cs.startOpSweep(ctx)
	cs.startConversationLaneHost(ctx, wiring.mode)
	cs.startEmergencyEventRelay(ctx)
	cs.startMaintenanceLoop(ctx)

	// G13 §6 sweep-before-serve: reconcile orphan in_flight rig-create idem
	// records (their goroutines did not survive this restart) BEFORE the API mux
	// starts serving, so a same-id retry can never re-clone over un-torn-down
	// debris. Best-effort — a partial-teardown failure is logged and leaves that
	// one record un-retryable, never blocking startup.
	if err := cs.sweepOrphanRigProvisions(ctx); err != nil {
		fmt.Fprintf(stderr, "api: rig-create boot sweep: %v\n", err) //nolint:errcheck // best-effort stderr
	}

	// Start API server if configured. Standalone city mode wraps the
	// single city in a SupervisorMux so every endpoint is served at its
	// real scoped path (/v0/city/{cityName}/...) — matching the
	// published OpenAPI contract. Clients should use NewCityScopedClient
	// with the city name (accessible via the supervisor's /v0/cities).
	if cfg.API.Port > 0 {
		bind := cfg.API.BindOrDefault()
		nonLocal := bind != "127.0.0.1" && bind != "localhost" && bind != "::1"
		readOnly := nonLocal && !cfg.API.AllowMutations
		if readOnly {
			fmt.Fprintf(stderr, "api: binding to %s — mutation endpoints disabled (non-localhost)\n", bind) //nolint:errcheck
		}
		// Standalone controller mode serves one existing city. It does
		// not own the supervisor registry/reconciler path required by
		// async POST /v0/city, so leave the initializer nil and let the
		// handler return 501 for create/unregister routes.
		cityResolver := &singleCityStateResolver{state: cs}
		apiMux := api.NewSupervisorMux(cityResolver, nil, readOnly, "controller", commit, time.Now())
		apiMux.WithAnyHostAllowed()
		censusPlane := newRunCensusPlane(apiMux, cityResolver)
		censusPlane.Start(ctx)
		defer censusPlane.Stop()
		// Gate city-config mutations on a signed write grant when configured.
		// Fail closed at boot if write-auth is required but no key is set, or if a
		// non-loopback + allow_mutations bind has no key and no ack knob (G10).
		if err := api.InstallWriteAuth(apiMux, cfg.API.WriteAuthVerifyKey, cfg.API.WriteAuthRequired, api.WriteAuthBindContext{
			NonLocal:        nonLocal,
			AllowMutations:  cfg.API.AllowMutations,
			AllowUnverified: cfg.API.WriteAuthAllowUnverified,
		}); err != nil {
			fmt.Fprintf(stderr, "api: write-auth: %v\n", err) //nolint:errcheck
			return 1
		}
		// Gate city reads on a signed read grant when configured. Fail closed at
		// boot if read-auth is required but no key is set.
		if err := api.InstallReadAuth(apiMux, cfg.API.ReadAuthVerifyKey, cfg.API.ReadAuthRequired); err != nil {
			fmt.Fprintf(stderr, "api: read-auth: %v\n", err) //nolint:errcheck
			return 1
		}
		// G23: a hardened bind (non-loopback + allow_mutations) previously booted
		// silent. Emit the loud unauthenticated-read-plane warning so an operator
		// cannot stand one up without seeing that the read surface needs a network
		// front. grantGated and readAuthInstalled are resolved the same way
		// InstallWriteAuth/InstallReadAuth did (both already succeeded, so a
		// configured key is valid); a read-auth verifier suppresses the warning
		// because the read plane is then authenticated.
		if nonLocal && cfg.API.AllowMutations {
			grantGated := false
			if v, verr := api.ResolveWriteAuthVerifier(cfg.API.WriteAuthVerifyKey, cfg.API.WriteAuthRequired); verr == nil && v != nil {
				grantGated = true
			}
			readAuthInstalled := false
			if v, verr := api.ResolveReadAuthVerifier(cfg.API.ReadAuthVerifyKey, cfg.API.ReadAuthRequired); verr == nil && v != nil {
				readAuthInstalled = true
			}
			warnUnauthenticatedReadPlane(stderr, bind, grantGated, readAuthInstalled)
		}
		addr := net.JoinHostPort(bind, strconv.Itoa(cfg.API.Port))
		apiLis, apiErr := net.Listen("tcp", addr)
		if apiErr != nil {
			fmt.Fprintf(stderr, "api: WARNING: listen %s failed: %v — continuing without API server\n", addr, apiErr) //nolint:errcheck // best-effort stderr
		} else {
			go func() {
				if err := apiMux.Serve(apiLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
					fmt.Fprintf(stderr, "api: %v\n", err) //nolint:errcheck // best-effort stderr
				}
			}()
			defer func() {
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				apiMux.Shutdown(shutCtx) //nolint:errcheck // best-effort cleanup
			}()
			fmt.Fprintf(stdout, "API server listening on http://%s\n", addr) //nolint:errcheck // best-effort stdout
		}
	}

	runPoolOnBoot(cfg, cityPath, shellRunHook, stderr)
	cr.run(ctx)
	cr.shutdown()

	rec.Record(events.Event{Type: events.ControllerStopped, Actor: "gc"})
	telemetry.RecordControllerLifecycle(context.Background(), "stopped")
	fmt.Fprintln(stdout, "Controller stopped.") //nolint:errcheck // best-effort stdout
	return 0
}

// singleCityStateResolver adapts a single api.State into an api.CityResolver
// so the standalone `gc controller` mode can run its single city behind a
// SupervisorMux. The resulting HTTP surface matches supervisor-mode exactly:
// every per-city operation is served at /v0/city/{cityName}/... . No bare
// /v0/foo alias exists.
type singleCityStateResolver struct {
	state api.State
}

func (r *singleCityStateResolver) ListCities() []api.CityInfo {
	return []api.CityInfo{{
		Name:    r.state.CityName(),
		Path:    r.state.CityPath(),
		Running: true,
	}}
}

func (r *singleCityStateResolver) CityState(name string) api.State {
	if name == r.state.CityName() {
		return r.state
	}
	return nil
}

// releaseStaleNameClaimsAtStartup is the one-time startup sweep that releases
// the runtime name claims closed configured named-session beads still hold
// (ga-n2d Gap C), run by both the standalone controller and the supervisor.
//
// It sweeps the SESSIONS store. Session beads are session class, so on a split
// city they live only in the class binding; the sweep used to read the work
// store and was a silent no-op there, leaving only the lazy reclaim (write-audit
// B8). On a single-store city the sessions store is the work store, so nothing
// changes.
func releaseStaleNameClaimsAtStartup(cs *controllerState, cfg *config.City, cityName string) (int, error) {
	if cs == nil {
		return 0, nil
	}
	sessions := cs.Stores().Sessions()
	if sessions == (beads.SessionStore{}) {
		return 0, nil
	}
	return sessionpkg.ReleaseStaleConfiguredNameClaims(sessions, cfg, cityName)
}
