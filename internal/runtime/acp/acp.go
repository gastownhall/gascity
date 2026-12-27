package acp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/processgroup"
	"github.com/gastownhall/gascity/internal/runtime"
)

// stopSocketReplyMargin is how much longer a cross-process stop waits for the
// owner's reply than the owner's own stop and reap graces, covering scheduling
// and the socket round trip.
const stopSocketReplyMargin = 2 * time.Second

// fallbackSocketDirName namespaces the short directory that holds control
// sockets whose canonical path under the provider directory would exceed
// [localsocket.PathLimit].
const fallbackSocketDirName = "gascity-acp"

// Config holds ACP provider settings.
type Config struct {
	HandshakeTimeout  time.Duration // default 30s
	NudgeBusyTimeout  time.Duration // default 60s
	OutputBufferLines int           // default 1000
	// TranscriptRoot is the directory receiving JSON-RPC capture transcripts
	// (citylayout.ACPTranscriptsDir for a city). Empty disables capture. See
	// capture.go for the file layout and format.
	TranscriptRoot string
	// StopGrace is how long Stop waits after SIGTERM before escalating to
	// SIGKILL. Default runtime.ManagedProcessStopGrace.
	StopGrace time.Duration
	// CancelTimeout is how long Interrupt waits for session/cancel to end
	// the in-flight turn before falling back to SIGINT. Default
	// DefaultCancelTimeout.
	CancelTimeout time.Duration
}

func (c *Config) handshakeTimeout() time.Duration {
	if c.HandshakeTimeout <= 0 {
		return 30 * time.Second
	}
	return c.HandshakeTimeout
}

func (c *Config) nudgeBusyTimeout() time.Duration {
	if c.NudgeBusyTimeout <= 0 {
		return 60 * time.Second
	}
	return c.NudgeBusyTimeout
}

// stopGrace returns the SIGTERM-to-SIGKILL grace. A Nudge whose stdin write
// fails waits the same bound for the exiting agent, so a Nudge racing with
// Stop still converges to the best-effort nil contract rather than surfacing
// a spurious error before SIGKILL lands.
func (c *Config) stopGrace() time.Duration {
	if c.StopGrace <= 0 {
		return runtime.ManagedProcessStopGrace
	}
	return c.StopGrace
}

// stopSocketTimeout bounds a cross-process stop request: the owner replies
// only after its stop grace and the post-SIGKILL reap grace have both run out,
// plus however long its SIGTERM and SIGKILL spend retrying an EPERM from a
// member that is still exiting.
func (c *Config) stopSocketTimeout() time.Duration {
	return c.stopGrace() + runtime.ManagedProcessReapGrace + processgroup.ManagedStopSignalRetryBudget + stopSocketReplyMargin
}

func (c *Config) outputBufferLines() int {
	if c.OutputBufferLines <= 0 {
		return defaultOutputBufferLines
	}
	return c.OutputBufferLines
}

// Provider manages agent sessions using the Agent Client Protocol.
type Provider struct {
	mu            sync.Mutex
	dir           string                  // socket/meta file directory
	conns         map[string]*sessionConn // in-process tracking
	workDirs      map[string]string       // session name → workDir (for CopyTo)
	cfg           Config
	events        *sessionEventHub
	turnEvents    turnEventHub
	activityWrite func(path string, data []byte) error                                         // test seam
	handshakeFunc func(context.Context, *sessionConn, string, []runtime.MCPServerConfig) error // test seam
	dial          func(network, addr string, timeout time.Duration) (net.Conn, error)          // test seam
	fenceChecked  func(name string)                                                            // test seam: runs between a fence check and its send
	environFunc   func() []string                                                              // test seam: replaces execenv.Environ

	// Post-SIGKILL wait seams. Zero values select the production bounds; none is
	// reachable from Config, which user config populates.
	reapGate         func(done <-chan struct{}) <-chan struct{} // test seam: stands in for a process-exit channel every bounded reap wait selects on
	reapBound        time.Duration                              // test seam: bound on a Start post-SIGKILL wait; zero is runtime.ManagedProcessReapGrace
	startupStopBound time.Duration                              // test seam: bound on Stop's startup-cancel wait; zero is stop grace plus reap grace
	stopLockBound    time.Duration                              // test seam: bound on Stop's lifecycle-lock wait; zero is the larger of the configured and default stop grace, plus reap grace
	stopLockPoll     time.Duration                              // test seam: Stop's lifecycle-lock retry interval; zero is 50ms
	afterHandshake   func(name string)                          // test seam: runs after Start's handshake outcome is known, before the cancel recheck
}

// Compile-time check.
var (
	_ runtime.Provider                    = (*Provider)(nil)
	_ runtime.InteractionProvider         = (*Provider)(nil)
	_ runtime.TransportCapabilityProvider = (*Provider)(nil)
	_ runtime.IdleWaitProvider            = (*Provider)(nil)
	_ runtime.IdleSnapshotProvider        = (*Provider)(nil)
	_ runtime.LivenessObserverWithError   = (*Provider)(nil)
	_ runtime.ListingAttestation          = (*Provider)(nil)
)

// NewProvider returns an ACP [Provider] that stores socket files in
// a default temporary directory.
func NewProvider(cfg Config) *Provider {
	return NewProviderWithDir(defaultProviderDir(), cfg)
}

// defaultProviderDir is the city-less state directory: one per user, because
// the path is otherwise identical for everyone on the host and [os.MkdirAll]
// succeeds on a directory someone else created first. The euid does not make
// the directory private on its own — [runtime.EnsurePrivateDir] validates
// ownership — but it keeps two legitimate users off one path so that validation
// is a real check rather than a permanent outage for whoever logs in second.
func defaultProviderDir() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("gc-acp-%d", os.Geteuid()))
}

// NewProviderWithDir returns an ACP [Provider] that stores socket files
// in the given directory. Useful for tests that need isolated state.
func NewProviderWithDir(dir string, cfg Config) *Provider {
	// Best-effort here and verified at the write path: a constructor cannot
	// report a squatted directory, and failing silently at construction would
	// hand back a Provider that writes anyway.
	_ = runtime.EnsurePrivateDir(dir)
	p := &Provider{
		dir:      dir,
		conns:    make(map[string]*sessionConn),
		workDirs: make(map[string]string),
		cfg:      cfg,
		events:   newSessionEventHub(),
	}
	if sd := p.socketDir(); sd != dir {
		_ = p.ensureSocketDir(sd)
	}
	return p
}

// SupportsTransport reports whether this provider can host the requested
// session transport.
func (p *Provider) SupportsTransport(transport string) bool {
	return transport == "acp"
}

// Start spawns an ACP agent process, performs the JSON-RPC handshake, and
// optionally sends the initial nudge. Returns an error if a session with
// that name already exists, the handshake fails, or the initial nudge cannot
// be delivered; a start that fails after spawning the agent stops it.
func (p *Provider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("acp start for %q: %w", name, err)
	}
	promptSuffix, err := commandLinePromptSuffix(cfg.PromptSuffix)
	if err != nil {
		return fmt.Errorf("session %q: %w", name, err)
	}
	// Build environment: inherit parent env + apply overrides. Empty overrides
	// withhold inherited variables, as they do for the other session runtimes.
	// The parent env is read through execenv.Environ so a native beads store
	// open projecting its scope's BEADS_* variables cannot leak into the session.
	// It is read before the lifecycle lock and the startup reservation, so a
	// Stop during the read finds no session, as one before Start does; a
	// canceled ctx, checked again after the read, abandons the start instead.
	// execenv.Environ never waits for an open's projection window, so the read
	// is short.
	env := p.environ()
	if len(cfg.Env) > 0 {
		keys := make([]string, 0, len(cfg.Env))
		for k := range cfg.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			env = envWithoutKey(env, k)
			if cfg.Env[k] == "" {
				continue
			}
			env = append(env, k+"="+cfg.Env[k])
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("acp start for %q: %w", name, err)
	}
	lock, err := p.lockLifecycle(name, true)
	if err != nil {
		return err
	}
	var startupDone chan struct{}
	// handedOver is true once the drain goroutine owns the reservation. Only the
	// Start goroutine reads or writes it, and it is set before the drain starts,
	// so exactly one owner runs the release: Start's deferred calls, or the drain.
	handedOver := false
	releaseReservation := func() {
		if lock != nil {
			_ = lock.Close()
			lock = nil
		}
		if startupDone != nil {
			close(startupDone)
			startupDone = nil
		}
	}
	releaseStartup := func() {
		if !handedOver {
			releaseReservation()
		}
	}
	defer releaseStartup()
	p.mu.Lock()

	// Check in-memory tracking first.
	if existing, ok := p.conns[name]; ok {
		if existing.alive() {
			p.mu.Unlock()
			return fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name)
		}
		// The leader has exited, but a tree still held has members that
		// outlived it; a replacement must not start beside them.
		if processgroup.HoldsTree(existing.cmd) {
			if err := terminateProcess(existing, p.cfg.stopGrace()); err != nil {
				p.mu.Unlock()
				return fmt.Errorf("stopping what the previous session %q left running: %w", name, err)
			}
		}
		delete(p.conns, name)
	}

	// Check socket for cross-process case.
	if p.socketAlive(name) {
		p.mu.Unlock()
		return fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name)
	}

	// Seed only classified metadata, before either the sentinel or socket can
	// advertise liveness. Discard sidecars from a dead incarnation first.
	p.cleanupMeta(name)
	seedMeta, _ := runtime.SplitEnvForMetaSeed(cfg.Env)
	for _, key := range runtime.MetaSeedKeys(seedMeta) {
		if err := p.SetMeta(name, key, seedMeta[key]); err != nil {
			p.cleanupMeta(name)
			p.mu.Unlock()
			return fmt.Errorf("seeding metadata for %q (%s): %w", name, key, err)
		}
	}

	// Reserve the name with a sentinel so concurrent Start calls for the
	// same name are rejected while we perform the slow handshake outside
	// the lock. The sentinel's done channel is open (not closed), so
	// alive() returns true and duplicate checks above will reject.
	// The cancel func lets Stop abort an in-progress handshake immediately.
	hsCtx, hsCancel := context.WithCancel(ctx)
	defer hsCancel()
	sentinel := &sessionConn{done: make(chan struct{}), cancel: hsCancel, pending: make(map[int64]chan JSONRPCMessage)}
	startupDone = sentinel.done
	p.conns[name] = sentinel

	// Store workDir for CopyTo.
	if cfg.WorkDir != "" {
		p.workDirs[name] = cfg.WorkDir
	}

	p.mu.Unlock()

	// clearSentinel removes the reservation on failure.
	clearSentinelEntry := func() {
		p.mu.Lock()
		if p.conns[name] == sentinel {
			delete(p.conns, name)
			delete(p.workDirs, name)
			p.cleanupMeta(name)
		}
		p.mu.Unlock()
	}
	clearSentinel := func() {
		if !handedOver {
			clearSentinelEntry()
		}
	}
	defer clearSentinel()

	// confirmDead waits for exited, the channel that closes once the SIGKILLed
	// process and its writes have drained, for at most the reap bound. It returns
	// true when the process was confirmed dead in time; the caller then clears the
	// reservation itself. On expiry the process may still be alive, so the
	// reservation stays: the sentinel (its done channel stays open, so IsRunning
	// is true and a retry gets ErrSessionExists), the lifecycle lock and the
	// metadata all move to one drain goroutine that waits for the same channel,
	// clears the sentinel and then releases the lock and startupDone, the order
	// the synchronous paths use. Releasing early would let this attempt's late
	// socket and metadata cleanup destroy a retry's state. The drain takes no ctx
	// (it must outlive a canceled Start) and lives until the process is confirmed
	// dead or gc exits, when the kernel releases the lock. It returns false.
	confirmDead := func(exited <-chan struct{}) bool {
		gated := p.gateReap(exited)
		timer := time.NewTimer(p.reapWaitBound())
		defer timer.Stop()
		select {
		case <-gated:
			return true
		case <-timer.C:
		}
		handedOver = true
		go func() {
			<-gated
			clearSentinelEntry()
			releaseReservation()
		}()
		return false
	}

	if err := runtime.StageSessionWorkDir(cfg); err != nil {
		clearSentinel()
		return fmt.Errorf("staging workdir for %q: %w", name, err)
	}

	command := cfg.Command
	if promptSuffix != "" {
		if cfg.PromptFlag != "" {
			command = command + " " + cfg.PromptFlag + " " + promptSuffix
		} else {
			command = command + " " + promptSuffix
		}
	}
	if command == "" {
		clearSentinel()
		return fmt.Errorf("acp provider requires a command")
	}
	if reason := runtime.ShellCommandUnavailable(command); reason != "" {
		clearSentinel()
		return fmt.Errorf("session %q command refused: %s", name, reason)
	}

	cmd, err := runtime.ShellSessionCommand(command)
	if err != nil {
		clearSentinel()
		return fmt.Errorf("preparing command for %q: %w", name, err)
	}
	if cfg.WorkDir != "" {
		cmd.Dir = cfg.WorkDir
	}

	// The control-socket marker lets any gc process attribute this agent, and
	// the tool children that inherit its environment, to a live owner; see
	// [Provider.FindRuntimesBySessionID]. It is appended after the cfg.Env
	// loop above and deliberately outranks a caller's entry for this key,
	// including the empty spelling that would otherwise withhold it:
	// attribution must not be caller-settable, or a caller could point the
	// marker at any live listener to make its agent read as tracked, or
	// withhold it to hide the agent from its own owner's handshake rescue.
	env = append(envWithoutKey(env, controlSocketEnv), controlSocketEnv+"="+p.controlSocketMarker(name))
	cmd.Env = env

	// Set up stdio pipes for JSON-RPC.
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		clearSentinel()
		return fmt.Errorf("creating stdin pipe for %q: %w", name, err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		clearSentinel()
		return fmt.Errorf("creating stdout pipe for %q: %w", name, err)
	}
	// Capture stderr to a bounded buffer for diagnostics. We use our
	// own pipe + goroutine (not cmd.Stderr) so that cmd.Wait() does not
	// block waiting for the stderr copy to finish after process kill.
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		clearSentinel()
		return fmt.Errorf("creating stderr pipe for %q: %w", name, err)
	}
	cmd.Stderr = stderrW
	var stderrBuf limitedWriter
	stderrBuf.max = 4096
	go func() {
		buf := make([]byte, 4096)
		for {
			n, readErr := stderrR.Read(buf)
			if n > 0 {
				stderrBuf.Write(buf[:n]) //nolint:errcheck
			}
			if readErr != nil {
				break
			}
		}
		stderrR.Close() //nolint:errcheck
	}()

	// Start the agent as the owner of its own process tree and keep the group
	// identity this spawn established. Every failure path below reaps that
	// tree, and resolving the group later is not equivalent: the monitor
	// goroutine's cmd.Wait can reap the leader first, after which a lookup
	// answers "no such group" while descendants are still running.
	pgid, err := processgroup.StartCommand(cmd, processgroup.SurviveRelease)
	if err != nil {
		stderrW.Close() //nolint:errcheck
		clearSentinel()
		return fmt.Errorf("starting session %q: %w", name, err)
	}
	// Close the write end — child inherits it; we only read.
	stderrW.Close() //nolint:errcheck

	// Create control socket for cross-process discovery. Its interrupt and
	// turn commands run the owner's logic once the connection exists.
	processDone := make(chan struct{})
	var owned atomic.Pointer[sessionConn]
	lis, err := p.startControlSocket(name, cmd, pgid, processDone, p.ownedControlCommands(name, &owned))
	if err != nil {
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		// No monitor goroutine exists yet, so reap the process here; the drain
		// waits on the same channel if the bounded wait expires.
		waited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(waited)
		}()
		err = fmt.Errorf("creating control socket for %q: %w", name, err)
		if !confirmDead(waited) {
			return p.startNotConfirmedDead(name, err)
		}
		clearSentinel()
		return err
	}

	sc := newSessionConn(cmd, stdinPipe, lis, p.cfg.outputBufferLines(), processDone)
	sc.pgid = pgid
	sc.token = seedMeta["GC_INSTANCE_TOKEN"]
	if f, ok := runtime.InputFenceFromEnv(cfg.Env); ok {
		sc.fence = f.Digest()
	}
	sc.capture = p.openCapture(name, cfg.Env, cmd.Process.Pid)
	owned.Store(sc)

	// Start readLoop before handshake so we can receive responses.
	go sc.readLoop(stdoutPipe)

	// Monitor process exit — clean up pending state, socket, and listener.
	// Socket cleanup happens BEFORE close(done) so that callers waiting
	// on sc.done (e.g., terminateProcess) can rely on the socket being
	// gone when done fires. Without this ordering, IsRunning can race:
	// Stop deletes the conn from the map, terminateProcess waits on done,
	// done closes, Stop returns — but the socket is still alive, so
	// IsRunning falls through to socketAlive and returns true.
	go func() {
		_ = cmd.Wait()
		// Order the read loop's exit ahead of the publisher's final flush so a
		// session/update the loop did dispatch cannot race publication
		// shutdown. This is ordering, not a drain guarantee: cmd.Wait closes
		// the stdout read end itself, so bytes still unread at that point are
		// not guaranteed to be dispatched.
		<-sc.readDone
		sc.capture.close(captureCloseTimeout)
		sc.drainPending(nil)
		sc.closeActivityPublisher()
		_ = os.Remove(p.sockNamePath(name))
		// Close unlinks the Unix socket. Do not remove its path again: another
		// provider can bind a replacement as soon as Close makes it disappear.
		lis.Close() //nolint:errcheck
		close(processDone)
		// The leader exiting is not the tree exiting. Ownership ends here only
		// if nothing is left; otherwise it is kept, because a stop or a
		// failed-start cleanup can still arrive, and the owned tree is the
		// only way to reach helpers the agent left running.
		_ = processgroup.ReleaseCommandIfEmpty(cmd)
		sc.markExited()
	}()

	// Perform ACP handshake with a deadline. hsCtx (created above with
	// WithCancel) is already cancellable by Stop. Add a timeout
	// child so handshake_timeout applies even when the parent has a
	// longer deadline.
	hsTimeoutCtx, hsTimeoutCancel := context.WithTimeout(hsCtx, p.cfg.handshakeTimeout())
	defer hsTimeoutCancel()
	// Response selects alone cannot cancel a backpressured handshake write.
	// Close only this startup's pipe, without acquiring either lifecycle lock.
	pipeClosed := make(chan struct{})
	stopClose := context.AfterFunc(hsTimeoutCtx, func() {
		_ = stdinPipe.Close()
		close(pipeClosed)
	})

	handshake := p.handshake
	if p.handshakeFunc != nil {
		handshake = p.handshakeFunc
	}
	handshakeErr := handshake(hsTimeoutCtx, sc, cfg.WorkDir, cfg.MCPServers)
	// Disarm and join before transferring ownership: a late callback must not
	// close a successful connection after Start returns or a retry begins.
	if !stopClose() {
		<-pipeClosed
	}
	if ctxErr := hsTimeoutCtx.Err(); ctxErr != nil {
		handshakeErr = errors.Join(handshakeErr, ctxErr)
	}
	hsTimeoutCancel()
	if err := handshakeErr; err != nil {
		// Handshake failed — kill the process. The monitor goroutine
		// handles listener/socket cleanup when the process exits.
		_ = stdinPipe.Close()
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		if !confirmDead(sc.done) {
			// Not confirmed dead: ProcessState is written inside cmd.Wait, so no
			// exit status is read (-1 is "unknown"); the stderr buffer is
			// mutex-protected.
			return p.startNotConfirmedDead(name, acpHandshakeStartError(name, err, -1, stderrBuf.String()))
		}
		clearSentinel()
		// The monitor closed done after cmd.Wait returned, so ProcessState is
		// safe to read. An agent that already exited on its own keeps its exit
		// status; one our SIGKILL ended reports a signal (ExitCode -1), so a 75
		// here is always the agent's own choice.
		return acpHandshakeStartError(name, err, cmd.ProcessState.ExitCode(), stderrBuf.String())
	}

	// Before committing the real conn, check whether Stop was called
	// during the handshake (which cancels hsCtx). If so, kill the process
	// and clean up — the caller of Stop expects the session to be gone.
	if p.afterHandshake != nil {
		p.afterHandshake(name)
	}
	if err := hsCtx.Err(); err != nil {
		_ = stdinPipe.Close()
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		err = fmt.Errorf("session %q was stopped during startup", name)
		if !confirmDead(sc.done) {
			return p.startNotConfirmedDead(name, err)
		}
		clearSentinel()
		return err
	}

	// Seed the sidecar synchronously at handshake completion. Start must not
	// advertise a cross-process activity-capable session until the first
	// durable value exists. Later updates use the non-blocking publisher.
	seed := time.Now()
	if err := p.publishActivity(name, seed); err != nil {
		_ = stdinPipe.Close()
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		err = fmt.Errorf("publishing initial activity for %q: %w", name, err)
		if !confirmDead(sc.done) {
			return p.startNotConfirmedDead(name, err)
		}
		clearSentinel()
		return err
	}
	publisher := newActivityPublisher(
		activityPublishInterval,
		time.Now(),
		func(stamp time.Time) error { return p.publishActivity(name, stamp) },
		func(err error) {
			fmt.Fprintf(os.Stderr, "acp: publishing activity for %q: %v\n", name, err)
		},
	)
	if err := sc.installActivityPublisher(publisher, seed); err != nil {
		_ = stdinPipe.Close()
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		err = fmt.Errorf("starting activity publication for %q: %w", name, err)
		if !confirmDead(sc.done) {
			return p.startNotConfirmedDead(name, err)
		}
		clearSentinel()
		return err
	}

	// Recheck cancellation under the same lock as Stop before committing.
	// Cancellation can arrive while the initial activity write is in progress.
	p.mu.Lock()
	if p.conns[name] != sentinel || hsCtx.Err() != nil {
		p.mu.Unlock()
		_ = stdinPipe.Close()
		_ = processgroup.KillCommandGroup(cmd, pgid, processgroup.Options{})
		err := fmt.Errorf("session %q was stopped during startup", name)
		if !confirmDead(sc.done) {
			return p.startNotConfirmedDead(name, err)
		}
		clearSentinel()
		return err
	}
	// Attach before publishing the connection so Stop, which finds it only
	// through p.conns, always reports closed after the attached exit.
	p.attachSessionEvents(name, sc)
	p.attachTurnEvents(name, cfg.Env, sc)
	p.conns[name] = sc
	p.mu.Unlock()
	// Stop must be able to close stdin even if initial delivery blocks. Failed
	// starts retain the lock through cleanup via the deferred release above.
	releaseStartup()

	// Keep delivery bound to this incarnation if Stop and a retry interleave.
	// A startup prompt the agent never received fails the start rather than
	// leaving a session that silently lacks it; every such error precedes the
	// prompt's delivery, so the caller's retry delivers it exactly once.
	if cfg.Nudge != "" {
		if err := p.nudgeConn(name, sc, runtime.TextContent(cfg.Nudge)); err != nil {
			err = fmt.Errorf("delivering the startup prompt to %q: %w", name, err)
			if stopErr := p.abandonStartup(name, sc); stopErr != nil {
				err = errors.Join(err, fmt.Errorf("stopping %q after the failed delivery: %w", name, stopErr))
			}
			return err
		}
	}

	return nil
}

// gateReap returns the channel a bounded post-SIGKILL wait selects on: exited
// itself, unless a test holds the process "not yet dead" through reapGate.
func (p *Provider) gateReap(exited <-chan struct{}) <-chan struct{} {
	if p.reapGate != nil {
		return p.reapGate(exited)
	}
	return exited
}

// reapWaitBound is how long Start waits, after SIGKILL, for the process to be
// confirmed dead before it hands the reservation to a drain.
func (p *Provider) reapWaitBound() time.Duration {
	if p.reapBound > 0 {
		return p.reapBound
	}
	return runtime.ManagedProcessReapGrace
}

// startupStopWaitBound is how long Stop waits for a still-starting session to
// release its reservation: Start may be inside a call no context interrupts
// (the work-directory staging or the fork) and then needs its own reap bound
// after SIGKILL.
func (p *Provider) startupStopWaitBound() time.Duration {
	if p.startupStopBound > 0 {
		return p.startupStopBound
	}
	return runtime.ManagedProcessStopGrace + runtime.ManagedProcessReapGrace
}

// stopLockWaitBound is how long Stop waits for the lifecycle lock. Another
// Stop may hold it for the whole configured stop grace plus the reap grace.
// A Start may hold it too, and its time does not shrink with a short stop
// grace, so the bound never drops below the default.
func (p *Provider) stopLockWaitBound() time.Duration {
	if p.stopLockBound > 0 {
		return p.stopLockBound
	}
	return max(p.cfg.stopGrace(), runtime.ManagedProcessStopGrace) + runtime.ManagedProcessReapGrace
}

// lifecycleLockPollInterval is how often Stop retries a held lifecycle lock.
const lifecycleLockPollInterval = 50 * time.Millisecond

// startNotConfirmedDead is the error Start returns when its post-SIGKILL wait
// expired and a drain now owns the reservation. It wraps both the sentinel and
// cause, so errors.Is sees each, and [runtime.IsSessionGone] stays false for it
// whatever text cause carries.
func (p *Provider) startNotConfirmedDead(name string, cause error) error {
	return fmt.Errorf("acp start for %q: the agent was not confirmed dead within %v of SIGKILL, so the name stays reserved until it is (%w): %w",
		name, p.reapWaitBound(), runtime.ErrProcessNotConfirmedDead, cause)
}

// lockLifecycleBounded takes the lifecycle lock for Stop. The lock is held
// across providers and processes, so a wedged holder elsewhere would block a
// kernel-blocking acquire forever; this polls the non-blocking form instead.
// Expiry reports [runtime.ErrProcessNotConfirmedDead], not ErrSessionExists:
// Stop's callers branch only on [runtime.IsSessionGone], and the stop is
// unconfirmed and retryable. Any other lock error returns at once.
func (p *Provider) lockLifecycleBounded(name string) (*os.File, error) {
	bound := p.stopLockWaitBound()
	poll := p.stopLockPoll
	if poll <= 0 {
		poll = lifecycleLockPollInterval
	}
	deadline := time.Now().Add(bound)
	for {
		lock, err := p.lockLifecycle(name, true)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, runtime.ErrSessionExists) {
			return nil, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("stopping %q: the lifecycle lock is still held after %v: %w", name, bound, runtime.ErrProcessNotConfirmedDead)
		}
		time.Sleep(min(poll, remaining))
	}
}

// abandonStartup ends sc, the connection Start committed for name, when Start
// cannot complete it. It acts on sc alone: when a concurrent Stop has already
// taken sc, that Stop owns its teardown and a replacement may own name.
func (p *Provider) abandonStartup(name string, sc *sessionConn) error {
	lock, err := p.lockLifecycle(name, false)
	if err != nil {
		return err
	}
	defer lock.Close() //nolint:errcheck

	p.mu.Lock()
	if p.conns[name] != sc {
		p.mu.Unlock()
		return nil
	}
	delete(p.conns, name)
	delete(p.workDirs, name)
	p.mu.Unlock()

	_ = sc.stdin.Close()
	if err := terminateProcess(sc, p.cfg.stopGrace()); err != nil && !runtime.IsSessionGone(err) {
		// As in Stop: keep a tree that is still held reachable, so a retry
		// acts on the same tree rather than finding nothing.
		if processgroup.HoldsTree(sc.cmd) {
			p.mu.Lock()
			if _, replaced := p.conns[name]; !replaced {
				p.conns[name] = sc
			}
			p.mu.Unlock()
		}
		return err
	}
	p.cleanupOwnMeta(name, sc.token)
	sc.emitClosed()
	return nil
}

// acpHandshakeStartError formats a failed handshake's Start error, including
// the agent's stderr tail for diagnostics. exitCode is the reaped agent's
// [os.ProcessState.ExitCode]: -1 when a signal ended it (including Start's own
// SIGKILL) or it was never reaped. When the agent exited with
// [runtime.ExitCodeTempFail], the launcher declared an endpoint capacity
// refusal and the error is a [runtime.CapacityError].
func acpHandshakeStartError(name string, hsErr error, exitCode int, stderr string) error {
	err := fmt.Errorf("acp handshake for %q: %w", name, hsErr)
	if stderr != "" {
		err = fmt.Errorf("acp handshake for %q: %w\nagent stderr:\n%s", name, hsErr, stderr)
	}
	if exitCode == runtime.ExitCodeTempFail {
		return &runtime.CapacityError{ExitCode: exitCode, Source: runtime.CapacitySourceExitStatus, Err: err}
	}
	return err
}

// openCapture opens the JSON-RPC capture transcript for one agent start, or
// returns nil (capture disabled) when no transcript root is configured, the
// session environment lacks GC_SESSION_ID or GC_CONTINUATION_EPOCH, or the file
// cannot be opened. Capture problems are reported on stderr and never fail
// the session.
func (p *Provider) openCapture(name string, env map[string]string, pid int) *transcriptCapture {
	if p.cfg.TranscriptRoot == "" {
		return nil
	}
	id := captureIdentity{
		SessionID:         env["GC_SESSION_ID"],
		SessionName:       name,
		ContinuationEpoch: env["GC_CONTINUATION_EPOCH"],
		RuntimeEpoch:      env["GC_RUNTIME_EPOCH"],
		PID:               pid,
	}
	if id.SessionID == "" || id.ContinuationEpoch == "" {
		fmt.Fprintf(os.Stderr, "acp: transcript capture for %q disabled: session env lacks GC_SESSION_ID or GC_CONTINUATION_EPOCH\n", name)
		return nil
	}
	c, err := openTranscriptCapture(p.cfg.TranscriptRoot, id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: transcript capture for %q disabled: %v\n", name, err)
		return nil
	}
	return c
}

// environ reads the parent environment a session inherits: execenv.Environ,
// unless a test replaced it.
func (p *Provider) environ() []string {
	if p.environFunc != nil {
		return p.environFunc()
	}
	return execenv.Environ()
}

func envWithoutKey(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}

// handshake performs the ACP initialize → initialized → session/new sequence.
func (p *Provider) handshake(ctx context.Context, sc *sessionConn, workDir string, mcpServers []runtime.MCPServerConfig) error {
	// Step 1: Send "initialize" request.
	initReq, _ := newInitializeRequest()
	ch, err := sc.sendRequest(initReq)
	if err != nil {
		return fmt.Errorf("sending initialize: %w", err)
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return fmt.Errorf("connection closed during initialize")
		}
		if resp.Error != nil {
			return fmt.Errorf("initialize error: %s", resp.Error.Message)
		}
	case <-ctx.Done():
		return fmt.Errorf("initialize timeout: %w", ctx.Err())
	case <-sc.done:
		return fmt.Errorf("process exited during initialize")
	}

	// Step 2: Send "initialized" notification.
	if err := sc.sendNotification(newInitializedNotification()); err != nil {
		return fmt.Errorf("sending initialized: %w", err)
	}

	// Step 3: Send "session/new" request.
	newReq, _ := newSessionNewRequest(workDir, mcpServers)
	// session/new carries MCP server env, headers and URLs; the capture
	// transcript gets a redacted copy.
	redactedParams, err := redactedSessionNewParams(workDir, mcpServers)
	if err != nil {
		return fmt.Errorf("sending session/new: %w", err)
	}
	ch, err = sc.sendRequestRedacted(newReq, redactedParams)
	if err != nil {
		return fmt.Errorf("sending session/new: %w", err)
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return fmt.Errorf("connection closed during session/new")
		}
		if resp.Error != nil {
			return fmt.Errorf("session/new error: %s", resp.Error.Message)
		}
		var result SessionNewResult
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			return fmt.Errorf("decoding session/new result: %w", err)
		}
		sc.mu.Lock()
		sc.sessionID = result.SessionID
		sc.mu.Unlock()
	case <-ctx.Done():
		return fmt.Errorf("session/new timeout: %w", ctx.Err())
	case <-sc.done:
		return fmt.Errorf("process exited during session/new")
	}

	return nil
}

// Stop terminates the named session. Returns nil if it doesn't exist
// (idempotent). Sends SIGTERM first, then SIGKILL after a grace period.
//
// A process that outlives SIGKILL yields [runtime.ErrProcessNotConfirmedDead],
// in-process or relayed from the owner's control socket. Stop then keeps the
// session's sidecars and socket for the retry: the process may still be alive.
//
// A dead connection whose name another provider has already rebound is not
// this provider's to tear down. Stop evicts its own stale bookkeeping and
// returns nil, leaving the replacement's process and sidecars alone: callers
// branch only on runtime.IsSessionGone, so a non-gone error on that steady
// state would be re-logged every reconciler tick, and the eviction is what
// lets IsRunning fall back to the socket probe instead of reporting the live
// replacement as dead.
func (p *Provider) Stop(name string) error {
	// Keep the reservation until Start has killed its process and drained all
	// writes. A retry must never race the old attempt's sidecar/socket cleanup.
	p.mu.Lock()
	if sc := p.conns[name]; sc != nil && sc.cmd == nil {
		if sc.cancel != nil {
			sc.cancel()
		}
		p.mu.Unlock()
		// Start owns the reservation until its process and writes drain; wait
		// for that, but not forever: Start may be inside a call no context
		// interrupts, or its drain may be waiting on an unkillable process. Stop
		// leaves the reservation and the metadata to the owner, and a retry
		// cancels again and waits again with a fresh bound.
		bound := p.startupStopWaitBound()
		timer := time.NewTimer(bound)
		defer timer.Stop()
		select {
		case <-sc.done:
			return nil
		case <-timer.C:
			return fmt.Errorf("stopping %q: its startup still holds the reservation after %v: %w", name, bound, runtime.ErrProcessNotConfirmedDead)
		}
	}
	p.mu.Unlock()
	lock, err := p.lockLifecycleBounded(name)
	if err != nil {
		return err
	}
	defer lock.Close() //nolint:errcheck

	p.mu.Lock()
	sc, ok := p.conns[name]
	if ok && !sc.alive() && p.socketAlive(name) {
		// A replacement owns this name. Drop only this provider's dead
		// bookkeeping — skipping cleanupMeta and process teardown keeps the
		// replacement's identity sidecars — so IsRunning stops short-circuiting
		// on the dead conn and falls through to the socket probe.
		//
		// A tree this provider still holds is not the replacement's, though:
		// its members outlived the old leader, and they are stopped first.
		if processgroup.HoldsTree(sc.cmd) {
			p.mu.Unlock()
			if err := terminateProcess(sc, p.cfg.stopGrace()); err != nil {
				return err
			}
			p.mu.Lock()
			if p.conns[name] == sc {
				delete(p.conns, name)
			}
			delete(p.workDirs, name)
			p.mu.Unlock()
			return nil
		}
		delete(p.conns, name)
		delete(p.workDirs, name)
		p.mu.Unlock()
		return nil
	}
	if ok {
		delete(p.conns, name)
	}
	delete(p.workDirs, name)
	p.mu.Unlock()

	if ok {
		// A leader that has exited leaves nothing to stop unless its tree is
		// still held, which means members outlived it.
		if !sc.alive() && !processgroup.HoldsTree(sc.cmd) {
			p.cleanupOwnMeta(name, sc.token)
			// cmd != nil is the observable proxy for "this conn came from
			// newSessionConn", which is what guarantees exitReported is
			// non-nil; emitClosed waits on that channel, and waiting on a nil
			// one would block Stop forever. Start's sentinel conn is the only
			// conn built outside newSessionConn, and Stop returns above before
			// reaching here for it.
			if sc.cmd != nil {
				sc.emitClosed()
			}
			return nil
		}
		_ = sc.stdin.Close()
		err := terminateProcess(sc, p.cfg.stopGrace())
		if err == nil || runtime.IsSessionGone(err) {
			p.cleanupOwnMeta(name, sc.token)
			sc.emitClosed()
			return nil
		}
		// Keep the session reachable while its tree is still held, so a retry
		// acts on the same tree rather than finding nothing.
		if processgroup.HoldsTree(sc.cmd) {
			p.mu.Lock()
			if _, replaced := p.conns[name]; !replaced {
				p.conns[name] = sc
			}
			p.mu.Unlock()
		}
		return err
	}

	// Fall back to socket (cross-process case).
	err = p.stopBySocket(name)
	if err == nil || runtime.IsSessionGone(err) {
		p.cleanupMeta(name)
		return nil
	}
	return err
}

// Interrupt cancels the session's in-flight prompt turn with ACP session/cancel
// and waits for it to settle: outstanding permission requests are answered
// canceled first, then session/cancel is sent, and the turn gets
// Config.CancelTimeout to end. A turn still open after that gets SIGINT to its
// process group, twice at most, a short wait each; if it is still open,
// Interrupt returns an error wrapping runtime.ErrInterruptNotSettled and the
// agent keeps running. Interrupt never kills the agent. With no turn in
// flight it sends nothing and returns nil. An agent that exits during the
// wait counts as settled.
//
// Best-effort for sessions this provider does not own: it returns nil if the
// session doesn't exist. A session owned by another process is interrupted
// there, through the control socket. The owner acknowledges the command at
// once and runs the cancel and settle itself, so this call does not wait for
// the turn to end, does not learn whether it did, and returns nil.
func (p *Provider) Interrupt(name string) error {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()
	if ok {
		return sc.interrupt(name, p.cfg.cancelTimeout())
	}

	// Fall back to socket (cross-process case).
	_ = p.sendSocketCommand(name, "interrupt", 2*time.Second)
	return nil
}

// IsRunning reports whether the named session has a live process.
func (p *Provider) IsRunning(name string) bool {
	obs, _ := p.ObserveLivenessWithError(name, nil)
	return obs.Running
}

// ObserveLivenessWithError implements [runtime.LivenessObserverWithError]. A
// session this provider owns answers from its process; any other answers from
// its control socket (see probeSessionSocket), so a probe that cannot tell
// returns an error wrapping [runtime.ErrRuntimeUnavailable] instead of
// absence. Process names are ignored, as in ProcessAlive.
func (p *Provider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()

	if ok {
		alive := sc.alive()
		return runtime.Liveness{Running: alive, Alive: alive}, nil
	}
	present, err := p.probeSessionSocket(name)
	return runtime.Liveness{Running: present, Alive: present}, err
}

// IsAttached always returns false — ACP sessions have no terminal.
func (p *Provider) IsAttached(_ string) bool { return false }

// Attach is not supported by the ACP provider.
func (p *Provider) Attach(_ string) error {
	return fmt.Errorf("acp provider does not support attach")
}

// ProcessAlive delegates to IsRunning. Returns true when processNames is
// empty (per the Provider contract).
func (p *Provider) ProcessAlive(name string, processNames []string) bool {
	if len(processNames) == 0 {
		return true
	}
	return p.IsRunning(name)
}

// Nudge sends a session/prompt to the named session. Waits for the agent to
// become idle before sending. Returns ErrSessionNotFound when this provider
// instance does not own the in-memory ACP connection. Returns nil if the
// agent process exits during the send (best-effort).
func (p *Provider) Nudge(name string, content []runtime.ContentBlock) error {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: ACP provider does not own session %q", runtime.ErrSessionNotFound, name)
	}
	return p.nudgeConn(name, sc, content)
}

// nudgeConn is Nudge on sc: an agent that exits before the prompt is
// written is no error (best-effort).
func (p *Provider) nudgeConn(name string, sc *sessionConn, content []runtime.ContentBlock) error {
	if err := p.sendPrompt(name, sc, content); !errors.Is(err, errAgentExited) {
		return err
	}
	return nil
}

// errAgentExited reports a prompt sendPrompt did not write because sc's agent
// exited first. Nudge's best-effort contract reads it as success; a fenced
// nudge reads it as a miss finding the incarnation dead.
var errAgentExited = errors.New("acp agent exited before the prompt was written")

// sendPrompt writes content to sc as a session/prompt turn, waiting for the
// agent to become nudgeable first. It returns errAgentExited when the agent
// exits before the write.
func (p *Provider) sendPrompt(name string, sc *sessionConn, content []runtime.ContentBlock) error {
	if !sc.alive() {
		return errAgentExited
	}

	// Serialize nudges per-session so that waitIdle → setActivePrompt →
	// sendRequest is atomic with respect to other concurrent Nudge calls.
	sc.nudgeMu.Lock()
	defer sc.nudgeMu.Unlock()

	// Re-check liveness under the lock. If an earlier Nudge observed the
	// process exit and returned nil while we were queued on nudgeMu, skip
	// the marshal+write work instead of tripping through the recovery path.
	if !sc.alive() {
		return errAgentExited
	}

	// Wait for agent to become idle. A turn held open by a permission
	// request refuses instead, so the answer is not stuck behind this wait.
	// The next turn starts only after the last one's idle channel has
	// closed; interrupt's guards depend on that (see markBusyLocked).
	if err := sc.waitNudgeable(p.cfg.nudgeBusyTimeout()); err != nil {
		if errors.Is(err, runtime.ErrNudgeRefusedPendingInteraction) {
			return fmt.Errorf("%w: %s", err, name)
		}
		return fmt.Errorf("agent %q busy, %w", name, err)
	}

	sc.mu.Lock()
	sessID := sc.sessionID
	sc.mu.Unlock()
	if sessID == "" {
		return fmt.Errorf("session %q has no ACP session ID", name)
	}

	msg, id := newSessionPromptRequest(sessID, content)

	// Set busy state BEFORE sendRequest so that dispatch can match the
	// response ID and clear it. If we set it after, a fast agent could
	// respond before setActivePrompt runs, leaving busy set permanently.
	// stdinMu is held from opening the turn's record through writing its
	// prompt: the record is published (ObserveTurn, TurnHistory, the turn
	// event) from the moment it opens, and a session/cancel aimed at the
	// turn must not reach the agent ahead of the prompt it cancels. The
	// prompt write is the only I/O in this section: dropped turn events are
	// logged after it, never while stdinMu is held.
	sc.stdinMu.Lock()
	lost, ok := sc.setActivePrompt(id)
	if !ok {
		sc.stdinMu.Unlock()
		// The stdout reader has drained, so no response could settle this
		// turn. An exiting agent keeps the best-effort nil contract. The bound
		// is stopGrace() for the same reason the pipe-write branch below uses
		// it: both wait out the identical "agent is exiting" race, so they must
		// move together when Config.StopGrace is tuned. A live agent whose
		// output can no longer be read is reported as an error instead of
		// receiving a turn that can never finish, but only after the full
		// bound, which is runtime.ManagedProcessStopGrace by default.
		select {
		case <-sc.done:
			return errAgentExited
		case <-time.After(p.cfg.stopGrace()):
			return fmt.Errorf("sending prompt to %q: %w", name, errACPConnClosed(name))
		}
	}

	if sc.afterPromptOpened != nil {
		sc.afterPromptOpened()
	}
	ch, err := sc.sendRequestStdinLocked(msg)
	sc.stdinMu.Unlock()
	logLostTurnEvents(lost)
	if err != nil {
		sc.abandonPrompt(id, err)
		// Non-pipe failures (e.g., marshal errors) have nothing to do with
		// the agent lifecycle, so surface them immediately rather than
		// stalling the caller on sc.done.
		if !isPipeWriteError(err) {
			return fmt.Errorf("sending prompt to %q: %w", name, err)
		}
		// Pipe write failed — the agent process is exiting (e.g., a prior
		// Interrupt delivered SIGINT and the agent died, or Stop closed
		// our stdin end between the alive() check and the write).
		// Sync on the existing lifecycle event: cmd.Wait() → drainPending →
		// close(sc.done). Once that fires, this is identical to the
		// !sc.alive() case above, so honor the best-effort contract by
		// returning nil. The bound matches terminateProcess's SIGTERM grace
		// period; the common path returns in microseconds.
		select {
		case <-sc.done:
			// A chronically flapping agent would otherwise be silent here;
			// a single stderr line lets ops distinguish "nothing happened"
			// from "agent died mid-write."
			fmt.Fprintf(os.Stderr, "acp: nudge to %q skipped (agent exiting): %v\n", name, err)
			return errAgentExited
		case <-time.After(p.cfg.stopGrace()):
			return fmt.Errorf("sending prompt to %q: %w", name, err)
		}
	}

	// Drain the response channel in the background. The read loop records
	// the turn outcome; a JSON-RPC error is also logged for operators.
	go func() {
		resp, ok := <-ch
		if !ok {
			return // connection closed, drainPending already cleaned up
		}
		if resp.Error != nil {
			// Best we can do: log via stderr. The prompt was sent, so
			// the error is informational, not actionable by the caller.
			fmt.Fprintf(os.Stderr, "acp: prompt error for %q: %s\n", name, resp.Error.Message)
		}
	}()

	return nil
}

// SendKeys is a no-op for ACP sessions (no terminal).
func (p *Provider) SendKeys(_ string, _ ...string) error {
	return nil
}

// RunLive is a no-op for ACP sessions.
func (p *Provider) RunLive(_ string, _ runtime.Config) error {
	return nil
}

// Peek returns the last N lines of captured output from session/update
// notifications.
func (p *Provider) Peek(name string, lines int) (string, error) {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()
	if !ok {
		return "", nil
	}
	return sc.peekLines(lines), nil
}

// SetMeta stores a key-value pair for the named session in a sidecar file.
//
// The sidecar carries session identity and drain state, which a reader can use
// to impersonate the session and a writer can use to forge a drain
// acknowledgement, so it is owner-only. The directory is re-checked on every
// write rather than trusted from construction: a squatted directory is not
// something a constructor can report.
func (p *Provider) SetMeta(name, key, value string) error {
	if err := runtime.EnsurePrivateDir(p.dir); err != nil {
		return err
	}
	return runtime.WritePrivateFile(p.metaPath(name, key), []byte(value))
}

// LocalIdentitySidecar implements [runtime.IdentitySidecarProvider]: GetMeta
// reads the session's local 0600 sidecar.
func (p *Provider) LocalIdentitySidecar() bool { return true }

// LivenessReadsFresh implements [runtime.FreshByConstruction].
func (p *Provider) LivenessReadsFresh() bool { return true }

// GetMeta retrieves a metadata value from a sidecar file.
// Returns ("", nil) if the key is not set.
func (p *Provider) GetMeta(name, key string) (string, error) {
	data, err := os.ReadFile(p.metaPath(name, key))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

// RemoveMeta removes a metadata sidecar file.
func (p *Provider) RemoveMeta(name, key string) error {
	err := os.Remove(p.metaPath(name, key))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// lastActivityMetaKey names the sidecar holding the durable last-activity
// stamp. Keeping it in the meta namespace means Stop's cleanupMeta already
// removes it along with the rest of the session's sidecar state.
const lastActivityMetaKey = "gc_last_activity"

// publishActivity atomically replaces the durable last-activity stamp. Atomic
// replacement prevents cross-process readers from observing a truncated or
// partially-written timestamp.
func (p *Provider) publishActivity(name string, t time.Time) error {
	path := p.metaPath(name, lastActivityMetaKey)
	data := []byte(t.UTC().Format(time.RFC3339Nano))
	var err error
	if p.activityWrite != nil {
		err = p.activityWrite(path, data)
	} else {
		err = fsys.WriteFileAtomic(fsys.OSFS{}, path, data, 0o600)
	}
	if err != nil {
		return fmt.Errorf("writing activity sidecar: %w", err)
	}
	return nil
}

// GetLastActivity returns the time of the last observed session/update, or the
// Start-time seed if none has been observed.
//
// It reads the in-process connection when this process owns it, and otherwise
// falls back to the durable stamp on disk — the same
// in-memory-then-cross-process shape that Stop, Interrupt and IsRunning
// already use for the control socket.
//
// The connection and in-memory stamp live only in the process that ran Start.
// The sidecar gives other processes the same last-observed protocol timestamp.
func (p *Provider) GetLastActivity(name string) (time.Time, error) {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()
	if ok {
		if t := sc.getLastActivity(); !t.IsZero() {
			return t, nil
		}
	}
	return p.persistedActivity(name)
}

// persistedActivity reads the durable last-activity stamp.
//
// A missing stamp is "unknown" (zero, nil) — the pre-existing contract for a
// session this provider knows nothing about. An unreadable or malformed stamp
// is an error rather than a silent zero.
func (p *Provider) persistedActivity(name string) (time.Time, error) {
	raw, err := p.GetMeta(name, lastActivityMetaKey)
	if err != nil {
		return time.Time{}, fmt.Errorf("reading last activity for %q: %w", name, err)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("parsing last activity for %q: %w", name, err)
	}
	return t, nil
}

// ClearScrollback clears the output buffer.
func (p *Provider) ClearScrollback(name string) error {
	p.mu.Lock()
	sc, ok := p.conns[name]
	p.mu.Unlock()
	if ok {
		sc.clearOutput()
	}
	return nil
}

// CopyTo copies src into the named session's working directory at relDst.
// Best-effort: returns nil if session unknown or src missing.
func (p *Provider) CopyTo(name, src, relDst string) error {
	p.mu.Lock()
	wd := p.workDirs[name]
	p.mu.Unlock()
	if wd == "" {
		return nil
	}
	if _, err := os.Stat(src); err != nil {
		return nil
	}
	dst := wd
	if relDst != "" {
		dst = filepath.Join(wd, relDst)
	}
	return runtime.StagePath(src, dst)
}

// ListRunning returns the names of all running sessions whose names
// match the given prefix, discovered via socket files. A socket that cannot be
// classified (see probeSessionSocket) leaves its name out, so the names come
// back with a [runtime.PartialListError] rather than as a complete list.
func (p *Provider) ListRunning(prefix string) ([]string, error) {
	dirs := []string{p.dir}
	if sd := p.socketDir(); sd != p.dir {
		// Legacy name-based sockets stay under p.dir; hashed ones may live in
		// the fallback, which is only trusted once it proves private.
		if _, err := os.Lstat(sd); err == nil {
			if err := p.ensureSocketDir(sd); err != nil {
				return nil, err
			}
			dirs = append(dirs, sd)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	seen := make(map[string]bool)
	var (
		names    []string
		failures []error
	)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			n := e.Name()
			if !strings.HasSuffix(n, ".sock") {
				continue
			}
			sn := p.socketNameForEntry(dir, strings.TrimSuffix(n, ".sock"))
			if !strings.HasPrefix(sn, prefix) || seen[sn] {
				continue
			}
			seen[sn] = true
			present, err := p.probeSessionSocket(sn)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			if present {
				names = append(names, sn)
			}
		}
	}
	if len(failures) > 0 {
		return names, &runtime.PartialListError{Err: errors.Join(failures...)}
	}
	return names, nil
}

// ListRunningComplete implements [runtime.ListingAttestation]: a socket that
// cannot be classified makes ListRunning partial, so an error-free result
// lists every running session.
func (p *Provider) ListRunningComplete() bool { return true }

func (p *Provider) metaPath(name, key string) string {
	return filepath.Join(p.dir, metaFilePrefix(name)+".meta."+metaFileKey(key))
}

// cleanupOwnMeta clears name's sidecars only while they still carry token, the
// one the stopped incarnation seeded. The lifecycle lock keeps any Start in
// this or another provider out while it runs, but a replacement another
// provider started earlier, beside a dead or unreachable conn of this one, has
// reseeded the sidecars with its own token and keeps them.
func (p *Provider) cleanupOwnMeta(name, token string) {
	if current, err := p.GetMeta(name, "GC_INSTANCE_TOKEN"); err == nil && current == token {
		p.cleanupMeta(name)
	}
}

// cleanupMeta removes all sidecar meta files for the named session.
func (p *Provider) cleanupMeta(name string) {
	matches, _ := filepath.Glob(filepath.Join(p.dir, metaFilePrefix(name)+".meta.*"))
	for _, m := range matches {
		os.Remove(m) //nolint:errcheck
	}
}

func metaFilePrefix(name string) string {
	return "m" + metaFileKey(name)
}

func metaFileKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// --- Unix socket helpers (same as subprocess) ---

func (p *Provider) legacySockPath(name string) string {
	return filepath.Join(p.dir, name+".sock")
}

func (p *Provider) sockKey(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "s" + hex.EncodeToString(sum[:4])
}

// fallbackSocketRoot is the owner-only root holding this user's hashed
// fallback socket directories. The effective uid keeps two users on one host
// from contending for the same root; Windows reports -1 and already gets a
// per-user temporary directory from [localsocket.FallbackDir].
func fallbackSocketRoot() string {
	ns := fallbackSocketDirName
	if euid := os.Geteuid(); euid >= 0 {
		ns = fmt.Sprintf("%s-%d", ns, euid)
	}
	return localsocket.FallbackDir(ns)
}

// fallbackDir is the short directory for this provider's control sockets when
// the canonical directory is too long to bind under.
func (p *Provider) fallbackDir() string {
	sum := sha256.Sum256([]byte(filepath.Clean(p.dir)))
	return filepath.Join(fallbackSocketRoot(), hex.EncodeToString(sum[:8]))
}

// socketDir is where hashed control sockets for this provider live: p.dir when
// a socket path there fits [localsocket.PathLimit], else fallbackDir. Every
// Provider built over the same directory computes the same answer, so the
// socket stays discoverable cross-process.
func (p *Provider) socketDir() string {
	candidate := filepath.Join(p.dir, p.sockKey("probe")+".sock")
	if len(candidate) <= localsocket.PathLimit {
		return p.dir
	}
	return p.fallbackDir()
}

// ensureSocketDir creates dir as owner-only state and verifies it. The
// fallback lives under a predictable shared temporary path, so its root is
// verified as well: a directory another user created first must fail closed
// rather than receive the control socket.
func (p *Provider) ensureSocketDir(dir string) error {
	if dir != p.dir {
		if err := runtime.EnsurePrivateDir(filepath.Dir(dir)); err != nil {
			return err
		}
	}
	return runtime.EnsurePrivateDir(dir)
}

func (p *Provider) sockPath(name string) string {
	return filepath.Join(p.socketDir(), p.sockKey(name)+".sock")
}

func (p *Provider) sockNamePath(name string) string {
	return filepath.Join(p.socketDir(), p.sockKey(name)+".name")
}

func (p *Provider) socketNameForEntry(dir, key string) string {
	data, err := os.ReadFile(filepath.Join(dir, key+".name"))
	if err != nil {
		return key
	}
	name := strings.TrimSpace(string(data))
	if name == "" {
		return key
	}
	return name
}

// ownedInterrupt returns the control socket's interrupt command for session
// name. The socket starts before the connection exists, so the command runs
// the owner's interrupt on the connection Start later stores in owned, and
// does nothing until then: no turn can be in flight before that.
func (p *Provider) ownedInterrupt(name string, owned *atomic.Pointer[sessionConn]) func() error {
	return func() error {
		if sc := owned.Load(); sc != nil {
			return sc.interrupt(name, p.cfg.cancelTimeout())
		}
		return nil
	}
}

// startControlSocket creates a unix socket for cross-process commands.
// owner runs the owner's logic for the interrupt and turn commands.
func (p *Provider) startControlSocket(name string, cmd *exec.Cmd, pgid int, done <-chan struct{}, owner controlCommands) (net.Listener, error) {
	sp := p.sockPath(name)
	namePath := p.sockNamePath(name)
	if err := p.ensureSocketDir(filepath.Dir(sp)); err != nil {
		return nil, err
	}
	os.Remove(sp) //nolint:errcheck
	_ = os.Remove(namePath)
	if err := runtime.WritePrivateFile(namePath, []byte(name)); err != nil {
		return nil, err
	}
	lis, err := net.Listen("unix", sp)
	if err != nil {
		os.Remove(namePath) //nolint:errcheck
		return nil, err
	}
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go handleControlConn(conn, cmd, pgid, done, p.cfg.stopGrace(), owner)
		}
	}()
	return lis, nil
}

// handleControlConn reads a command from the connection and acts on the process.
// A "stop" requests a cooperative shutdown and force-reaps the owned tree after
// stopGrace. An "interrupt" is fire-and-forget: it replies at once and runs
// owner.interrupt, the owner's session/cancel-and-settle logic, in the
// background. "turn" and "interrupt-turn <id>" answer from the owner's turn
// record (see turn_identity.go). An unknown command closes the connection
// unanswered.
//
// A failed stop answers "err: <reason>" rather than "ok". The caller is a
// remote process deciding whether the session is gone; telling it the stop
// succeeded when the tree is still running hands it a false clear, and it has
// no other way to find out.
// A process that outlives SIGKILL answers [runtime.StopReplyNotConfirmedDead].
func handleControlConn(conn net.Conn, cmd *exec.Cmd, pgid int, done <-chan struct{}, stopGrace time.Duration, owner controlCommands) {
	defer conn.Close()                                     //nolint:errcheck
	conn.SetReadDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		return
	}
	reply := func(err error) {
		if errors.Is(err, runtime.ErrProcessNotConfirmedDead) {
			conn.Write([]byte(runtime.StopReplyNotConfirmedDead + "\n")) //nolint:errcheck
			return
		}
		if err != nil {
			fmt.Fprintf(conn, "err: %v\n", err) //nolint:errcheck
			return
		}
		conn.Write([]byte("ok\n")) //nolint:errcheck
	}
	line := scanner.Text()
	if turnID, ok := strings.CutPrefix(line, controlInterruptTurn); ok && turnID != "" {
		fmt.Fprintf(conn, "%s\n", owner.interruptTurn(turnID)) //nolint:errcheck
		return
	}
	switch line {
	case controlTurn:
		fmt.Fprintf(conn, "%s\n", owner.turn()) //nolint:errcheck
	case "stop":
		reply(processStopError(processgroup.TerminateManagedCommand(cmd, pgid, done, stopGrace, processgroup.Options{})))
	case "interrupt":
		// The settle can take the whole cancel_timeout plus the SIGINT
		// retries, far longer than the caller's socket deadline, and the
		// caller does not wait for it. Nobody reads a result, so a turn
		// that does not settle is only logged here.
		go func() {
			if err := owner.interrupt(); err != nil {
				fmt.Fprintf(os.Stderr, "acp: interrupt via control socket: %v\n", err)
			}
		}()
		conn.Write([]byte("ok\n")) //nolint:errcheck
	case "ping":
		conn.Write([]byte("ok\n")) //nolint:errcheck
	case "pid":
		fmt.Fprintf(conn, "%d\n", cmd.Process.Pid) //nolint:errcheck
	}
}

// socketAlive reports whether the session's control socket accepts a
// connection. A socket that cannot be classified reads as not alive.
func (p *Provider) socketAlive(name string) bool {
	present, _ := p.probeSessionSocket(name)
	return present
}

// socketProbeTimeout bounds one control-socket dial in probeSessionSocket.
const socketProbeTimeout = 500 * time.Millisecond

// probeSessionSocket classifies the named session's control socket, trying the
// hashed path and then the legacy name-based one. It is the one answer behind
// IsRunning, ObserveLivenessWithError and ListRunning:
//   - (true, nil): a path accepted the connection. The owner closes its
//     listener when the process exits, so the session is running even when it
//     is too busy to answer a ping.
//   - (false, nil): every path is missing, refuses connections, or is too long
//     to bind (see [runtime.ClassifyControlSocketDial] for what refused means
//     off Linux).
//   - (false, err): no path connected and one failed another way (a dial
//     timeout, EACCES); err wraps [runtime.ErrRuntimeUnavailable].
func (p *Provider) probeSessionSocket(name string) (bool, error) {
	paths, unknown := p.controlSocketPaths(name)
	for _, sp := range paths {
		if runtime.UnixSocketPathTooLong(sp) {
			continue
		}
		conn, err := p.dialSocket(sp, socketProbeTimeout)
		switch runtime.ClassifyControlSocketDial(err) {
		case runtime.ControlSocketPresent:
			_ = conn.Close()
			return true, nil
		case runtime.ControlSocketUnknown:
			if unknown == nil {
				unknown = err
			}
		}
	}
	if unknown != nil {
		return false, fmt.Errorf("%w: acp control socket for %q: %w", runtime.ErrRuntimeUnavailable, name, unknown)
	}
	return false, nil
}

// trustedSocketDir reports whether hashed sockets under socketDir may be
// dialed. p.dir is always trusted. A missing fallback holds no socket
// (false, nil). A fallback that exists but fails the private check is an
// error wrapping [runtime.ErrRuntimeUnavailable].
func (p *Provider) trustedSocketDir() (bool, error) {
	sd := p.socketDir()
	if sd == p.dir {
		return true, nil
	}
	if _, err := os.Lstat(sd); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("%w: acp fallback socket dir: %w", runtime.ErrRuntimeUnavailable, err)
	}
	if err := p.ensureSocketDir(sd); err != nil {
		return false, fmt.Errorf("%w: acp fallback socket dir: %w", runtime.ErrRuntimeUnavailable, err)
	}
	return true, nil
}

// controlSocketPaths lists the control-socket paths to dial for name: the
// hashed path when its directory is trusted, then the legacy name-based one.
// The error is non-nil when the fallback directory exists but is not private;
// the hashed path is then left out.
func (p *Provider) controlSocketPaths(name string) ([]string, error) {
	ok, err := p.trustedSocketDir()
	if !ok {
		return []string{p.legacySockPath(name)}, err
	}
	return []string{p.sockPath(name), p.legacySockPath(name)}, nil
}

func (p *Provider) dialSocket(path string, timeout time.Duration) (net.Conn, error) {
	if p.dial != nil {
		return p.dial("unix", path, timeout)
	}
	return net.DialTimeout("unix", path, timeout)
}

// sendSocketCommand connects to the session's control socket and sends a command.
func (p *Provider) sendSocketCommand(name, command string, timeout time.Duration) error {
	paths, dirErr := p.controlSocketPaths(name)
	// An untrusted fallback directory is reported over any later legacy-path
	// miss, so the caller sees the runtime as unavailable, never the session
	// as gone.
	lastErr, firstActionableErr := dirErr, dirErr
	for _, sp := range paths {
		if runtime.UnixSocketPathTooLong(sp) {
			// Nothing can be bound here; a dial would fail with EINVAL.
			lastErr = fmt.Errorf("acp control socket path is too long to bind: %w", os.ErrNotExist)
			continue
		}
		err := func(path string) error {
			conn, err := p.dialSocket(path, timeout)
			if err != nil {
				return err
			}
			defer conn.Close()                        //nolint:errcheck
			conn.SetDeadline(time.Now().Add(timeout)) //nolint:errcheck
			_, err = fmt.Fprintf(conn, "%s\n", command)
			if err != nil {
				return err
			}
			scanner := bufio.NewScanner(conn)
			if scanner.Scan() {
				switch scanner.Text() {
				case "ok":
					return nil
				case runtime.StopReplyNotConfirmedDead:
					return runtime.ErrProcessNotConfirmedDead
				}
			}
			if err := scanner.Err(); err != nil {
				return err
			}
			return fmt.Errorf("unexpected response from socket")
		}(sp)
		if err == nil {
			return nil
		}
		if !isUnavailableSocketError(err) && firstActionableErr == nil {
			firstActionableErr = err
		}
		lastErr = err
	}
	if firstActionableErr != nil {
		return firstActionableErr
	}
	return lastErr
}

// stopBySocket connects to a session's control socket and asks it to stop.
func (p *Provider) stopBySocket(name string) error {
	err := p.sendSocketCommand(name, "stop", p.cfg.stopSocketTimeout())
	if err != nil {
		if isUnavailableSocketError(err) {
			os.Remove(p.sockPath(name)) //nolint:errcheck
			_ = os.Remove(p.sockNamePath(name))
			return nil
		}
		return err
	}
	return nil
}

func isUnavailableSocketError(err error) bool {
	return err != nil && runtime.ClassifyControlSocketDial(err) == runtime.ControlSocketAbsent
}

// Capabilities reports ACP provider capabilities. ACP sessions are headless,
// so attachment is never reportable — but session/update notifications are a
// real activity signal, durably stamped by GetLastActivity's sidecar so it
// survives the process boundary.
//
// Declaring the capability allows activity-aware policies to use the signal.
// Those policies remain independently configured; activity age alone does not
// diagnose the reason updates stopped.
func (p *Provider) Capabilities() runtime.ProviderCapabilities {
	return runtime.ProviderCapabilities{CanReportActivity: true}
}

// SleepCapability reports that ACP sessions support timed-only idle sleep.
func (p *Provider) SleepCapability(string) runtime.SessionSleepCapability {
	return runtime.SessionSleepCapabilityTimedOnly
}

// isPipeWriteError reports whether err originated from writing to a closed
// stdin pipe — the signal that the agent process exited between our alive()
// check and the write. os.ErrClosed covers the window where exec.Cmd.Wait has
// already closed the parent's StdinPipe but sc.done is not yet closed. Other
// sendRequest failures (marshal errors, etc.) are unrelated to lifecycle and
// should surface immediately. readLoopCause is the read-side twin for stdout.
func isPipeWriteError(err error) bool {
	return errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed)
}

// terminateProcess requests a cooperative stop and, after grace, force-reaps the
// owned process tree.
func terminateProcess(sc *sessionConn, grace time.Duration) error {
	return processStopError(processgroup.TerminateManagedCommand(sc.cmd, sc.pgid, sc.done, grace, processgroup.Options{}))
}

func processStopError(err error) error {
	if errors.Is(err, processgroup.ErrProcessNotConfirmedDead) {
		return fmt.Errorf("%w: %w", runtime.ErrProcessNotConfirmedDead, err)
	}
	return err
}
