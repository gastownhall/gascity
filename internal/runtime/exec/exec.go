package exec

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/execgrace"
	"github.com/gastownhall/gascity/internal/runtime"
)

// Provider implements [runtime.Provider] by delegating each operation to
// a user-supplied script via fork/exec. The script receives the operation
// name as its first argument, following the Git credential helper pattern.
//
// Exit codes: 0 = success, 1 = error (stderr has message), 2 = unknown
// operation (treated as success for forward compatibility, except from ops
// that cannot be unknown; see [classifyExecExit]).
type Provider struct {
	script       string
	timeout      time.Duration
	startTimeout time.Duration // used only for Start(); includes readiness polling

	// cityName and cityPath scope every op to the city this provider serves
	// (GC_EXEC_CITY_NAME, GC_EXEC_CITY_PATH), when citySet; see
	// NewProviderForCity.
	cityName, cityPath string
	citySet            bool

	// RPP handshake result, resolved lazily per instance (see
	// handshake.go). A success is cached for the provider's life; an error
	// is cached for handshakeRetryAfter, so a broken `protocol` op degrades
	// probes to the zero-capability floor without re-running on every call.
	handshakeMu       sync.Mutex
	handshakeRan      bool
	handshakeRetrying bool
	handshakeAt       time.Time
	handshakeInfo     runtime.ProtocolInfo
	handshakeErr      error

	// execUnsupported remembers an `exec` exit 2 from a pack whose
	// successful handshake does not declare proc.exec, so the driving
	// methods stop spawning `exec` before every dedicated op. An exit 2
	// while the handshake is failing is not remembered (see Exec).
	execUnsupported atomic.Bool

	// readyPrompts maps a session name to the ready-prompt prefix it was
	// started with, so WaitForIdle scans for that agent's prompt (see idle.go).
	readyPrompts sync.Map

	// setupTimeout and setupMaxTimeout budget each host pre_start and
	// session_setup command gc runs for a pack sharing the host filesystem
	// (hoststage.go; WithSetupTimeouts). setupWarnings receives the non-fatal
	// diagnostics of that work and of a start's best-effort ready-prompt
	// publish (warnings); nil is os.Stderr.
	setupTimeout    time.Duration
	setupMaxTimeout time.Duration
	setupWarnings   io.Writer

	// scanListingTimeout bounds the listing the orphan sweep's
	// process-table scan reads to track its roots (process_scan.go); zero
	// is defaultScanListingTimeout.
	scanListingTimeout time.Duration

	// hostSetupDue holds the names whose `provision` config gc stripped of
	// its host work (provisionBox), so the launch that follows runs their
	// session_setup on the host (execTransport.Launch).
	hostSetupDue sync.Map

	// reads keeps the answers of the plain reads for a short TTL
	// (read_cache.go); nil reads through.
	reads *readCache

	// weldedProvision holds the names provisionBox started with the welded
	// `start` op, because the handshake did not then declare a separable
	// launch: that op launched the agent and took the first turn, so the
	// launch that follows must not launch again or hand the turn back, even
	// if a handshake retry has declared a separable launch since
	// (execTransport.Launch). That launch, or a Stop, forgets the name.
	weldedProvision sync.Map

	// handbacks holds the first turn a separable launch handed back
	// (startup_ladder.go).
	handbacks startupHandbacks

	// httpTokenWarned records that the provider has warned about a raw
	// BEADS_HTTP_TOKEN it kept out of a start config (wire_env.go).
	httpTokenWarned atomic.Bool
}

type startupWatchEvent struct {
	Content string `json:"content"`
}

var startupWatchFirstEventTimeout = runtime.StartupDialogTimeout

const startupWatchCloseTimeout = 200 * time.Millisecond

// NewProvider returns an exec [Provider] that delegates to the given script.
// The script path may be absolute, relative, or a bare name resolved via
// exec.LookPath.
func NewProvider(script string, opts ...Option) *Provider {
	p := &Provider{
		script:       script,
		timeout:      30 * time.Second,
		startTimeout: 120 * time.Second,
		setupTimeout: defaultSetupTimeout,
		reads:        newReadCache(readCacheTTLFromEnv()),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// NewProviderForCity returns an exec [Provider] for the given script that
// runs every op with GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH set to the city
// it serves, so a script shared by several cities on one backend can scope
// its boxes and listings to this one.
func NewProviderForCity(script, cityName, cityPath string, opts ...Option) *Provider {
	p := NewProvider(script, opts...)
	p.cityName, p.cityPath, p.citySet = cityName, cityPath, true
	return p
}

// cityEnv returns the env an op of a provider built for a city runs with:
// gc's environment, read through execenv.Environ without a session's
// identity (sessionlessEnviron), plus the city. It is nil otherwise. Read
// it before arming the op's deadline, so the read is not the op's.
func (p *Provider) cityEnv() []string {
	if !p.citySet {
		return nil
	}
	return append(sessionlessEnviron(), "GC_EXEC_CITY_NAME="+p.cityName, "GC_EXEC_CITY_PATH="+p.cityPath)
}

// opEnv returns the env a bounded op runs with: cityEnv for a provider built
// for a city, else gc's environment read through execenv.Environ, without
// a session's identity (sessionlessEnviron). Like cityEnv, read it before
// arming the op's deadline.
func (p *Provider) opEnv() []string {
	if env := p.cityEnv(); env != nil {
		return env
	}
	return sessionlessEnviron()
}

// withDeadline returns env plus GC_EXEC_DEADLINE_MS: the milliseconds left,
// rounded down and never negative, until ctx's deadline — the earlier of the
// op's own timeout and any deadline its parent already carried. A ctx with
// no deadline leaves env as it is. Call it with the op's armed ctx, on the
// env opEnv read before arming it.
func withDeadline(ctx context.Context, env []string) []string {
	deadline, ok := ctx.Deadline()
	if !ok {
		return env
	}
	ms := max(time.Until(deadline).Milliseconds(), 0)
	return append(env, "GC_EXEC_DEADLINE_MS="+strconv.FormatInt(ms, 10))
}

// run executes the script with the given args using the default timeout.
func (p *Provider) run(stdinData []byte, args ...string) (string, error) {
	return p.runWithTimeout(p.timeout, stdinData, args...)
}

// runWithTimeout executes the script with the given args and timeout,
// optionally piping stdinData to its stdin. Returns the trimmed stdout
// on success.
//
// Exit code 2 is treated as success (unknown operation — forward compatible)
// on every op but start, provision, and is-attached; see [classifyExecExit].
// Any other non-zero exit code returns an error wrapping stderr.
func (p *Provider) runWithTimeout(dur time.Duration, stdinData []byte, args ...string) (string, error) {
	return p.runWithContext(context.Background(), dur, stdinData, args...)
}

// runWithContext executes the script using the given parent context with
// the specified timeout, optionally piping stdinData to its stdin.
func (p *Provider) runWithContext(parent context.Context, dur time.Duration, stdinData []byte, args ...string) (string, error) {
	return p.runCapped(parent, dur, 0, stdinData, args...)
}

// cachedRun is run for one of the plain reads the read cache keeps
// (readCacheOps): an identical read within the TTL answers from the cache.
func (p *Provider) cachedRun(stdinData []byte, args ...string) (string, error) {
	return p.reads.read(readCacheKey(stdinData, args...), func() (string, error) {
		return p.run(stdinData, args...)
	})
}

// freshRun is run for a plain read whose answer decides what gc does to a
// box: it always asks the script, and refreshes the read cache.
func (p *Provider) freshRun(stdinData []byte, args ...string) (string, error) {
	return p.reads.fresh(readCacheKey(stdinData, args...), func() (string, error) {
		return p.run(stdinData, args...)
	})
}

// runCapped is runWithContext with stdout capped at limit bytes (0: no
// cap). Output past the cap is discarded and fails the op, without echoing
// any of it. An op that may change a session clears the read cache before
// and after it runs.
func (p *Provider) runCapped(parent context.Context, dur time.Duration, limit int, stdinData []byte, args ...string) (string, error) {
	if len(args) > 0 && !opLeavesStateAlone(args[0]) {
		p.reads.invalidate()
		defer p.reads.invalidate()
	}
	env := p.opEnv()
	ctx, cancel := context.WithTimeout(parent, dur)
	defer cancel()

	cmd := exec.CommandContext(ctx, p.script, args...)
	if err := execenv.CheckBatchFileArgs(cmd); err != nil {
		return "", fmt.Errorf("exec provider %s: %w", args[0], err)
	}
	cmd.Env = withDeadline(ctx, env)
	// Run the adapter in its own process group with TERM-then-kill
	// cancellation (execgrace.Apply) so cooperative cancellation reaches a
	// foreground child (e.g. a readiness sleep in the adapter), not just the
	// shell leader — without this the shell defers its rollback trap until
	// the child returns, and the forced kill wins first, leaking any resource
	// the adapter already created (e.g. a Docker container). The grace also
	// ensures Go forcibly closes I/O pipes after the context expires, even if
	// grandchild processes (e.g. sleep in a shell script) still hold them open.
	cancellationAccepted := execgrace.Apply(cmd, 2*time.Second)

	stdout := cappedBuffer{limit: limit}
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if stdinData != nil {
		cmd.Stdin = bytes.NewReader(stdinData)
	}

	err := cmd.Run()
	if err == nil {
		if stdout.over {
			return "", fmt.Errorf("exec provider %s %s: %w", p.script, strings.Join(args, " "), &stdoutOverCapError{limit: limit})
		}
		return strings.TrimRight(stdout.buf.String(), "\n"), nil
	}

	// An accepted cancellation action wins over the adapter's exit status. In
	// particular, a TERM trap may use protocol-reserved exit 2; treating that as
	// an unsupported operation would turn cancellation into success. Signal can
	// race with process completion: a delivered SIGTERM makes cancellation the
	// observed winner, while os.ErrProcessDone leaves the flag false and
	// preserves the ordinary exit result because completion was observed first.
	// Neither result claims physical signal-delivery ordering.
	if cancellationAccepted.Delivered() {
		return "", p.cancellationError(ctx.Err(), stderr.String(), args)
	}
	return "", p.runError(err, stderr.String(), &stdout, args)
}

// stdoutOverCapError is a successful op whose stdout ran past runCapped's
// cap: the op failed, without echoing any of its output.
type stdoutOverCapError struct{ limit int }

func (e *stdoutOverCapError) Error() string {
	return fmt.Sprintf("stdout over %d bytes", e.limit)
}

// cappedBuffer collects stdout up to limit bytes (0: no limit) and records
// whether more was written. It accepts every write, so a script printing
// past the cap is not killed by a broken pipe before its exit is read.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (c *cappedBuffer) Write(b []byte) (int, error) {
	if c.over || c.limit > 0 && c.buf.Len()+len(b) > c.limit {
		c.over = true
		return len(b), nil
	}
	return c.buf.Write(b)
}

// cancellationError formats the error returned when a delivered cancellation
// wins over the adapter's own exit status, preferring the context's cause and
// attaching any adapter stderr for context.
func (p *Provider) cancellationError(ctxErr error, stderr string, args []string) error {
	cancelErr := ctxErr
	if cancelErr == nil {
		cancelErr = context.Canceled
	}
	if errMsg := strings.TrimSpace(stderr); errMsg != "" {
		return fmt.Errorf("exec provider %s %s: %s: %w", p.script, strings.Join(args, " "), errMsg, cancelErr)
	}
	return fmt.Errorf("exec provider %s %s: %w", p.script, strings.Join(args, " "), cancelErr)
}

// startCollisionPhrases are the adapter stderr idioms that mean "a live session
// already owns this name". exec is the only provider that INFERS
// [runtime.ErrSessionExists] from the adapter's message instead of returning it
// structurally, so this list is the whole detector — and packs word the refusal
// differently ("already exists" and "already running" are both in use).
//
// Under-matching is the dangerous direction: the sentinel is what stops
// cleanupAfterStartFailure from tearing down the box a healthy session is
// already running in, so an unrecognized phrasing costs a live session. A false
// match only forgoes cleanup of one box.
var startCollisionPhrases = []string{"already exists", "already running"}

// runError maps an ordinary (non-cancellation) cmd.Run failure onto the
// provider's contract via [classifyExecExit]. A failure that is not an exit
// status (the script could not run at all) classifies as no exit code. stdout
// (nil when the caller captured none) is discarded, except the outcome line
// of a driving op's exit 80, which the error keeps (keepsOutcomeStdout).
func (p *Provider) runError(runErr error, stderr string, stdout *cappedBuffer, args []string) error {
	code := -1
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		code = exitErr.ExitCode()
	}
	errMsg := strings.TrimSpace(stderr)
	if errMsg == "" {
		errMsg = runErr.Error()
	}
	op := ""
	if len(args) > 0 {
		op = args[0]
	}
	strict := code == 2 && p.exitTwoIsStrict(op)
	base := &opExitError{op: op, code: code, msg: errMsg, stdout: keepsOutcomeStdout(op, code, stdout), err: fmt.Errorf("exec provider %s %s: %s", p.script, strings.Join(args, " "), errMsg)}
	return classifyExecExit(op, code, errMsg, strict, base)
}

// opExitError is an op's failure with the op, exit code and stderr message
// it ended with, so a caller can read a code the contract reserves (exit 73
// under fresh_only) without parsing text. It reads as its wrapped error.
// stdout is empty but for a driving op's exit 80 (input-outcome), where it
// is the outcome line, at most InputOutcomeStdoutCap bytes.
type opExitError struct {
	op     string
	code   int
	msg    string
	stdout string
	err    error
}

func (e *opExitError) Error() string { return e.err.Error() }

func (e *opExitError) Unwrap() error { return e.err }

// classifyExecExit maps an adapter op's exit code and message onto the
// provider's contract. base is the formatted adapter error. Exit code 2 is an
// unknown operation treated as success (forward compatible, nil error),
// except from ops that cannot be unknown, where it is an ordinary failure:
// start (a pack that cannot start is not a provider), provision (it runs only
// for a pack that declared proc.provision), is-attached (it runs only for a
// pack that declared report-attachment; [Provider.IsAttachedWithError]
// reports its failure as "could not tell"), the observe.v1 ops, and
// server-stop (it runs only for a pack that declared server-lifecycle). strict
// is an exit 2 the pack's declarations oblige it not to give
// (Provider.exitTwoIsStrict), which fails as strictExitTwo maps it. A start
// or provision op's name collision maps to [runtime.ErrSessionExists], so
// gc's non-fresh start paths read a provision refused because the name is
// taken as a collision; a start-op [runtime.ExitCodeTempFail] is an endpoint
// capacity refusal ([runtime.CapacityError]); everything else is base
// unchanged.
func classifyExecExit(op string, code int, msg string, strict bool, base error) error {
	switch {
	case code == 2 && strict:
		return strictExitTwo(op, base)
	case code == 2 && !exitTwoIsFailure(op):
		return nil
	case (op == "start" || op == "provision") && isStartCollision(msg):
		return fmt.Errorf("%w: %w", runtime.ErrSessionExists, base)
	case op == "start" && code == runtime.ExitCodeTempFail:
		return &runtime.CapacityError{ExitCode: code, Source: runtime.CapacitySourceExitStatus, Err: base}
	default:
		return base
	}
}

// exitTwoIsFailure reports whether op cannot be an unknown operation, so an
// exit 2 from it is a failure rather than the forward-compatible no-op.
func exitTwoIsFailure(op string) bool {
	switch op {
	case "start", "provision", launchOp, "is-attached", "observe", "inventory", "kill-object", serverStopOp:
		return true
	default:
		return false
	}
}

// exitTwoIsStrict reports whether this pack's exit 2 from op is a failure
// rather than the unknown-op no-op: from an op a v2-ready script must
// implement (strictWhenReady), from a metadata op of a pack that un-welds
// start (metaOp), or from a driving op of a pack that selected
// carrier.ops (opsCarrierDrivingOp), which declared the op and has no other
// way to drive the session, so a nudge it never delivered is not reported
// delivered. A driving op of a pack declaring input-outcome is declared
// too, so its exit 2 fails. It reads the op's name before the handshake, so
// the `protocol` op's own failure never re-enters the handshake it is
// answering.
func (p *Provider) exitTwoIsStrict(op string) bool {
	if strictWhenReady(op) && p.v2Ready() {
		return true
	}
	if metaOp(op) && p.supportsSeparableLaunch() {
		return true
	}
	if inputOutcomeOp(op) && p.inputOutcomesDeclared() {
		return true
	}
	return opsCarrierDrivingOp(op) && p.opsCarrierSelected()
}

// strictWhenReady reports an op a v2-ready script must implement, whose
// exit 2 is therefore a failure rather than the unknown-op no-op.
func strictWhenReady(op string) bool {
	switch op {
	case "stop", "get-meta", "set-meta", "remove-meta", "peek":
		return true
	default:
		return false
	}
}

// metaOp reports one of the three metadata ops. A pack that un-welds start
// must implement them (supportsSeparableLaunch): its first turn is bound to
// the launch identity gc publishes with set-meta and read back with get-meta
// (publishLaunchIdentity), so an exit 2 from one is a missing store, never
// the unknown-op no-op.
func metaOp(op string) bool {
	switch op {
	case "get-meta", "set-meta", "remove-meta":
		return true
	default:
		return false
	}
}

// opsCarrierDrivingOp reports one of the five driving ops carrier.ops
// selects in place of tmux over exec.
func opsCarrierDrivingOp(op string) bool {
	switch op {
	case "nudge", "peek", "send-keys", "interrupt", "clear-scrollback":
		return true
	default:
		return false
	}
}

// strictExitTwo is a strict exit 2 from op (Provider.exitTwoIsStrict): a stop
// that stopped nothing ([runtime.ErrStopUnsupported]), a metadata op with no
// store ([runtime.ErrMetaUnsupported]), or a driving op, a peek included,
// that did nothing (the op's failure, never an empty screen or a delivered
// nudge). (is-running needs no entry: its exit 2 already reads as no answer.
// A v2-ready listing is `inventory`, whose exit 2 is a failure like any
// other.)
func strictExitTwo(op string, base error) error {
	switch op {
	case "stop":
		return fmt.Errorf("%w: %w", runtime.ErrStopUnsupported, base)
	case "get-meta", "set-meta", "remove-meta":
		return fmt.Errorf("%w: %w", runtime.ErrMetaUnsupported, base)
	default:
		return base
	}
}

// isStartCollision reports whether a failed start or provision op's message
// says the name is already taken by a live session.
func isStartCollision(errMsg string) bool {
	lower := strings.ToLower(errMsg)
	for _, phrase := range startCollisionPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// runWithTTY executes the script with the terminal inherited (for Attach).
func (p *Provider) runWithTTY(args ...string) error {
	cmd := exec.Command(p.script, args...)
	if err := execenv.CheckBatchFileArgs(cmd); err != nil {
		return fmt.Errorf("exec provider %s: %w", args[0], err)
	}
	cmd.Env = p.opEnv()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Start creates a new session by invoking: script start <name>
// with the session config as JSON on stdin. Uses startTimeout (default
// 120s) instead of the normal timeout to allow for readiness polling.
//
// After the script returns, Start handles startup dialogs (workspace
// trust, bypass permissions) in Go using Peek + SendKeys, sharing the
// same logic as the tmux provider via [runtime.AcceptStartupDialogs].
//
// For a pack sharing the host filesystem, Start first stages the work dir
// and runs pre_start on the host (fatal: no box is created), leaves that
// work out of the start config, and runs session_setup on the host once the
// agent is up (hoststage.go). It does that host work only into a name the
// pack reports holding no live box (vacant, or held by a dead box the start
// recycles): into a name a running box holds it would re-run pre_start in a
// live session's work dir, and a name whose occupancy read fails may be
// one, so there it sends the full config instead.
//
// A [runtime.Config.FreshOnly] start is startFresh's.
func (p *Provider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if cfg.FreshOnly {
		return p.startFresh(ctx, name, cfg)
	}
	p.rememberReadyPrompt(name, cfg)
	// Was this name already occupied before we touched it? Asked structurally,
	// before the attempt, because it is the only question whose answer cannot
	// be garbled by how the adapter happens to word a refusal — and it is the
	// question the teardown below actually depends on.
	before := p.readOccupancy(name)
	occupiedBefore, occupancyKnown := before.occupied, before.definite
	foreignBox := occupancyKnown && occupiedBefore

	hostWork := before.holdsNoLiveBox() && p.sharesHostFS()
	data, err := p.startConfigFor(ctx, name, cfg, hostWork)
	if err != nil {
		return err
	}
	var saved savedPaneFence
	if !occupancyKnown || occupiedBefore {
		saved = p.clearInputFence(ctx, name)
	}
	if _, err = p.runWithContext(ctx, p.startTimeout, data, "start", name); err != nil {
		if startFailureKeepsBox(err, foreignBox) {
			// The live session keeps its box, so it keeps its fence too.
			p.restoreInputFence(context.WithoutCancel(ctx), name, saved)
		}
		return p.cleanupAfterStartFailure(name, err, foreignBox)
	}
	if publishFailed, err := p.finishStart(ctx, name, cfg); err != nil {
		if publishFailed && startFailureKeepsBox(err, foreignBox) {
			// The box was up before the attempt and stays: its pane, unless
			// the start op replaced its process, keeps the fence it held.
			p.restoreInputFence(context.WithoutCancel(ctx), name, saved)
		}
		return p.cleanupAfterStartFailure(name, err, foreignBox)
	}
	if hostWork {
		p.runHostSessionSetup(ctx, name, cfg)
	}
	return nil
}

// finishStart runs what follows a successful welded `start` op, for Start
// and startFresh alike: it publishes the agent pane's input fence, then its
// ready prompt, then dismisses startup dialogs. publishFailed reports that
// the error is the fence publish's.
func (p *Provider) finishStart(ctx context.Context, name string, cfg runtime.Config) (publishFailed bool, err error) {
	if err := p.publishInputFence(ctx, name, cfg); err != nil {
		return true, err
	}
	p.publishReadyPrompt(ctx, name, cfg)
	if err := p.dismissStartupDialogs(ctx, name, cfg); err != nil {
		return false, fmt.Errorf("exec provider: dismissing startup dialogs: %w", err)
	}
	return false, nil
}

// cleanupAfterStartFailure tears down the box the adapter may already have
// created before startErr, and returns the error Start should report. By the
// time the `start` op fails the box usually exists — the adapter provisions it
// and then blocks polling for readiness, so the common failure is gc hitting
// its own startTimeout with the box already up. Without this teardown that box
// is orphaned, and because a fresh session name is minted per attempt the retry
// leaks another one.
//
// Two conditions skip the teardown, because in both of them the box belongs to
// a live session rather than to this attempt, and stopping it would destroy a
// healthy session:
//
//   - [runtime.ErrSessionExists] — the adapter refused in wording
//     startCollisionPhrases recognizes.
//   - foreignBox — the adapter reported the box already up BEFORE this attempt
//     ran, which is the same fact established structurally instead of by
//     reading prose. That distinction matters wherever a session name is a
//     function of agent identity (named sessions, tmux_alias pools): a retry
//     deliberately re-targets the name the previous attempt used, so collisions
//     are steady state, and a
//     phrasing this package has never seen would otherwise tear down a live
//     agent's box on an ordinary retry (ga-vcjr9). A pack that cannot answer
//     `is-running` reports neither occupancy nor vacancy and keeps the previous
//     behavior exactly — the gate only ever withholds a teardown, never adds
//     one.
//
// Stop deliberately runs on its own background context (see run), so cleanup
// still happens when the caller's context is the thing that died.
func (p *Provider) cleanupAfterStartFailure(name string, startErr error, foreignBox bool) error {
	if startFailureKeepsBox(startErr, foreignBox) {
		return startErr
	}
	if stopErr := p.Stop(name); stopErr != nil {
		return errors.Join(startErr, fmt.Errorf("exec provider: cleanup after startup failure: %w", stopErr))
	}
	return startErr
}

// startFailureKeepsBox reports whether a failed start leaves the box in
// place because it belongs to a live session (cleanupAfterStartFailure).
func startFailureKeepsBox(startErr error, foreignBox bool) bool {
	return foreignBox || errors.Is(startErr, runtime.ErrSessionExists)
}

// supportsSeparableLaunch reports whether the pack un-welds provisioning from the
// agent launch: it must implement the box-without-agent `provision` op
// (proc.provision) and a way for the controller to launch the agent: the
// `launch` op (proc.launch), or the `exec` op (proc.exec) it drives tmux over
// with the default carrier, which carrier.ops rules out. Otherwise the welded
// `start` op provisions and launches in one shot (compat). Gates
// [runtime.TransportCapabilities.SeparableLaunch]. (Un-weld B3b.)
func (p *Provider) supportsSeparableLaunch() bool {
	info, err := p.Protocol()
	return err == nil && info.SeparableLaunch()
}

// provisionBox creates the box for name. When the pack supports a separable
// launch it runs the `provision` op (box + staging + pre_start, NO agent); the
// agent is launched separately by launchAgent. Otherwise it falls back to the
// welded Start (which both provisions and launches). (Un-weld B3b.) For a pack
// sharing the host filesystem, and as in Start only into a name the pack
// reports holding no live box, the host work precedes `provision` and is
// left out of its config; session_setup then follows the launch
// (execTransport.Launch). `provision` is never sent the first turn, which
// the launch hands back for its caller to queue (finishSeparableLaunch).
func (p *Provider) provisionBox(ctx context.Context, name string, cfg runtime.Config) error {
	p.rememberReadyPrompt(name, cfg)
	p.weldedProvision.Delete(name)
	if !p.supportsSeparableLaunch() {
		if err := p.Start(ctx, name, cfg); err != nil {
			return err
		}
		p.weldedProvision.Store(name, struct{}{})
		return nil
	}
	p.hostSetupDue.Delete(name)
	hostWork := p.sharesHostFS() && p.holdsNoLiveBox(name)
	data, err := p.startConfigFor(ctx, name, withoutNudge(cfg), hostWork)
	if err != nil {
		return err
	}
	if _, err := p.runWithContext(ctx, p.startTimeout, data, "provision", name); err != nil {
		return err
	}
	if hostWork {
		p.hostSetupDue.Store(name, struct{}{})
	}
	return nil
}

// launchAgent starts the agent for a pack with a separable launch; for a welded
// pack it is a no-op (provisionBox / Start already launched). A pack declaring
// proc.launch is sent the `launch` op (runLaunchOp). Otherwise the agent starts
// in the in-box tmux session over the `exec` op. The launch is idempotent: it
// respawns the pane if the session already exists (relaunch into a warm box) and
// otherwise creates it (first launch after provision). A FreshOnly launch never
// respawns: an existing agent session fails it, as an ordinary start failure, so
// startFresh's token-gated cleanup removes the box it provisioned. It then
// publishes the launch's identity, whose failure fails the launch as a
// failed fence publish does (publishLaunchIdentity), and dismisses startup
// dialogs — the same Go-side orchestration the welded Start runs. The
// `exec` op runs in the box's working directory and the box env is set at
// provision time, so neither an explicit -c nor -e is needed (workdir + env
// are provision-half). (Un-weld B3b.)
// It clears the turn an earlier launch of name handed back; this launch's own
// is handed back after it (finishSeparableLaunch).
func (p *Provider) launchAgent(ctx context.Context, name string, cfg runtime.Config) error {
	p.rememberReadyPrompt(name, cfg)
	if !p.supportsSeparableLaunch() {
		return nil
	}
	p.handbacks.set(name, runtime.StartupNudge{})
	if p.launchDeclared() {
		if err := p.runLaunchOp(ctx, name, cfg); err != nil {
			return err
		}
		if err := p.publishLaunchIdentity(ctx, name, cfg); err != nil {
			return err
		}
		p.publishReadyPrompt(ctx, name, cfg)
		return p.dismissStartupDialogs(ctx, name, cfg)
	}
	command := cfg.Command
	if command == "" {
		command = defaultLaunchShell
	}
	var argv []string
	if _, code, _ := p.Exec(ctx, name, []string{"tmux", "has-session", "-t", execTmuxSession}); code == 0 {
		if cfg.FreshOnly {
			return fmt.Errorf("exec provider: fresh launch in %q found an existing agent session", name)
		}
		argv = []string{"tmux", "respawn-pane", "-k", "-t", execTmuxSession, command}
	} else {
		argv = []string{"tmux", "new-session", "-d", "-s", execTmuxSession, command}
	}
	// The agent pane's fence changes in the same tmux command list that
	// launches the agent, so no input fenced for another incarnation is
	// let through between them.
	argv = append(argv, p.launchFenceArgs(name, cfg)...)
	if _, code, err := p.Exec(ctx, name, argv); err != nil {
		return fmt.Errorf("exec provider: launching agent in %q: %w", name, err)
	} else if code != 0 {
		return fmt.Errorf("exec provider: launching agent in %q: tmux exited %d", name, code)
	}
	if err := p.publishLaunchIdentity(ctx, name, cfg); err != nil {
		return err
	}
	p.publishReadyPrompt(ctx, name, cfg)
	return p.dismissStartupDialogs(ctx, name, cfg)
}

// Relaunch re-launches the agent for the reconciler's launch-only-drift path
// ([runtime.RelaunchProvider]). For a separable pack (proc.provision) it
// relaunches the agent in the warm box (launchAgent) — no reprovision — and,
// for a pack sharing the host filesystem, then runs session_setup on the host
// again, as the launch after provision does and as tmux re-runs it on a
// relaunch, and hands the first turn back for its caller to queue
// (finishSeparableLaunch). A launch that fails, its identity publish
// included, fails the relaunch and hands nothing back. Pre_start and
// staging are not redone: the box is warm. A welded pack has no in-place
// relaunch (the agent is welded into `start`), so it degrades to a full
// reprovision (Stop+Start), which is still correct. On a
// v2-ready welded pack the Start is FreshOnly, after `observe` confirms the
// name absent.
func (p *Provider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	if p.supportsSeparableLaunch() {
		if err := p.launchAgent(ctx, name, cfg); err != nil {
			return err
		}
		p.finishSeparableLaunch(ctx, name, cfg, p.sharesHostFS())
		return nil
	}
	if err := p.Stop(name); err != nil {
		return err
	}
	if !p.v2Ready() {
		return p.Start(ctx, name, cfg)
	}
	if err := p.awaitAbsent(ctx, name); err != nil {
		return err
	}
	return p.startFresh(ctx, name, cfg)
}

func (p *Provider) dismissStartupDialogs(ctx context.Context, name string, cfg runtime.Config) error {
	if !runtime.ShouldAcceptStartupDialogs(cfg) {
		return nil
	}

	dialogTimeout := runtime.StartupDialogTimeout()
	// Gate external-CLAUDE.md-import auto-acceptance to imports within this
	// session's own repository; an import that escapes the repo (a third-party
	// or system path) is left for a human rather than auto-trusted.
	trustRoot := runtime.WithTrustedImportRoot(runtime.WorkspaceImportTrustRoot(ctx, cfg.WorkDir))
	snapshots, closeWatch, ok, err := p.startStartupWatch(ctx, name, startupWatchFirstEventTimeout())
	if err != nil {
		return err
	}
	if ok {
		streamObserved, streamErr := runtime.AcceptStartupDialogsFromStreamWithStatus(ctx, dialogTimeout, snapshots,
			func(keys ...string) error { return p.SendKeys(name, keys...) },
			trustRoot,
		)
		closeErr := closeWatch()
		switch {
		case streamErr != nil:
			return streamErr
		case closeErr == nil && streamObserved:
			return nil
		default:
			return runtime.AcceptStartupDialogs(ctx,
				func(lines int) (string, error) { return p.Peek(name, lines) },
				func(keys ...string) error { return p.SendKeys(name, keys...) },
				trustRoot,
			)
		}
	}

	return runtime.AcceptStartupDialogs(ctx,
		func(lines int) (string, error) { return p.Peek(name, lines) },
		func(keys ...string) error { return p.SendKeys(name, keys...) },
		trustRoot,
	)
}

func (p *Provider) startStartupWatch(
	ctx context.Context,
	name string,
	firstEventTimeout time.Duration,
) (<-chan string, func() error, bool, error) {
	env := p.opEnv()
	watchCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(watchCtx, p.script, "watch-startup", name)
	if err := execenv.CheckBatchFileArgs(cmd); err != nil {
		cancel()
		return nil, nil, false, fmt.Errorf("exec provider watch-startup: %w", err)
	}
	cmd.Env = withDeadline(watchCtx, env)
	// Startup watchers are short-lived probes; tear them down quickly once the
	// dialog helper is finished so Start cannot stall behind a sleeping wrapper.
	cmd.WaitDelay = 250 * time.Millisecond

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, false, fmt.Errorf("startup watcher stdout pipe: %w", err)
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, nil, false, fmt.Errorf("startup watcher start: %w", err)
	}

	type firstResult struct {
		content     string
		unsupported bool
		err         error
	}

	first := make(chan firstResult, 1)
	events := make(chan string, 1)
	done := make(chan error, 1)

	go func() {
		defer close(events)

		scanner := bufio.NewScanner(stdout)
		emitted := false
		for scanner.Scan() {
			var event startupWatchEvent
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				decodeErr := fmt.Errorf("startup watcher decode: %w", err)
				if !emitted {
					first <- firstResult{err: decodeErr}
				}
				cancel()
				_ = cmd.Wait()
				done <- decodeErr
				return
			}
			if !emitted {
				emitted = true
				first <- firstResult{content: event.Content}
			}
			if err := watchCtx.Err(); err != nil {
				done <- formatStartupWatchError(stderr.String(), cmd.Wait())
				return
			}
			select {
			case events <- event.Content:
			case <-watchCtx.Done():
				done <- formatStartupWatchError(stderr.String(), cmd.Wait())
				return
			}
		}

		scanErr := scanner.Err()
		waitErr := cmd.Wait()
		if !emitted {
			if isUnknownOperation(waitErr) {
				first <- firstResult{unsupported: true}
				done <- nil
				return
			}
			if scanErr != nil {
				first <- firstResult{err: fmt.Errorf("startup watcher scan: %w", scanErr)}
				done <- scanErr
				return
			}
			if waitErr != nil {
				err := formatStartupWatchError(stderr.String(), waitErr)
				first <- firstResult{err: err}
				done <- err
				return
			}
			first <- firstResult{unsupported: true}
			done <- nil
			return
		}
		if scanErr != nil {
			done <- fmt.Errorf("startup watcher scan: %w", scanErr)
			return
		}
		done <- formatStartupWatchError(stderr.String(), waitErr)
	}()

	var (
		timeout <-chan time.Time
		timer   *time.Timer
	)
	if firstEventTimeout > 0 {
		timer = time.NewTimer(firstEventTimeout)
		timeout = timer.C
		defer timer.Stop()
	}

	var result firstResult
	select {
	case result = <-first:
	case <-timeout:
		cancel()
		_ = waitStartupWatch(done)
		return nil, nil, false, nil
	case <-ctx.Done():
		cancel()
		_ = waitStartupWatch(done)
		return nil, nil, false, ctx.Err()
	}
	if result.unsupported {
		cancel()
		_ = waitStartupWatch(done)
		return nil, nil, false, nil
	}
	if result.err != nil {
		cancel()
		_ = waitStartupWatch(done)
		return nil, nil, false, result.err
	}

	closeWatch := func() error {
		cancel()
		return waitStartupWatch(done)
	}

	return events, closeWatch, true, nil
}

func waitStartupWatch(done <-chan error) error {
	select {
	case err := <-done:
		if err == nil || errors.Is(err, context.Canceled) || isCanceledStartupWatchError(err) {
			return nil
		}
		return err
	case <-time.After(startupWatchCloseTimeout):
		return nil
	}
}

func isCanceledStartupWatchError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "signal: killed") ||
		strings.Contains(msg, "signal: terminated") ||
		strings.Contains(msg, "exit status 137") ||
		strings.Contains(msg, "exit status 143")
}

func isUnknownOperation(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 2
}

func formatStartupWatchError(stderr string, err error) error {
	if err == nil {
		return nil
	}
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		return err
	}
	return fmt.Errorf("startup watcher: %s", stderr)
}

// DismissKnownDialogs best-effort clears known trust/permissions dialogs on a
// running session using a bounded timeout.
//
// Unlike the startup path (dismissStartupDialogs), this mid-session clear is
// deliberately not given a trusted import root: exec has no reliable
// mid-session work-dir lookup for a running box (the workdir is provision-half
// and is not persisted to queryable meta), so there is no exec analog of tmux's
// GetPaneWorkDir here. Leaving the root empty means the external-CLAUDE.md-import
// modal fails closed on this path — it is left for a human rather than
// auto-accepted — which is the safe asymmetry: the common startup case is
// gated, and the rare mid-session re-surface (resume/reattach) never
// auto-trusts an unverified import.
//
// Under a ctx input fence, a pack that cannot fence refuses before any peek
// or key (runtime.RefuseUnfenceableCtx); one that can runs the whole call as
// one fenced operation of the carrier guard: the fence is proven before the
// first peek, every dialog key is guarded on that proof, and a miss after a
// key reached the pane is partial.
func (p *Provider) DismissKnownDialogs(ctx context.Context, name string, timeout time.Duration) error {
	if err := runtime.RefuseUnfenceableCtx(ctx, p, name); err != nil {
		return err
	}
	peek := func(lines int) (string, error) { return p.Peek(name, lines) }
	f, ok := runtime.InputFenceFrom(ctx)
	if !ok {
		return runtime.AcceptStartupDialogsWithTimeout(ctx, timeout, peek,
			func(keys ...string) error { return p.SendKeys(name, keys...) })
	}
	c, err := p.fencedCarrier(name)
	if err != nil {
		return err
	}
	return p.fencedResult(name, c.FencedKeys(ctx, name, f, func(sendKeys func(keys ...string) error) error {
		return runtime.AcceptStartupDialogsWithTimeout(ctx, timeout, peek, sendKeys)
	}))
}

// Stop destroys the named session: script stop <name>
func (p *Provider) Stop(name string) error {
	p.forgetReadyPrompt(name)
	p.weldedProvision.Delete(name)
	_, err := p.run(nil, "stop", name)
	return err
}

// execTmuxSession is the in-box session the undeclared tmux carrier addresses.
// carrier.ops packs instead use their dedicated driving ops.
const execTmuxSession = "main"

// defaultLaunchShell is the in-box command launchAgent runs when the config
// carries no Command (a holding shell, matching the welded packs' default).
const defaultLaunchShell = "/bin/sh"

// opsCarrierSelected requires an explicit successful handshake declaration.
// Unknown tokens and a failed handshake retain the undeclared tmux default.
func (p *Provider) opsCarrierSelected() bool {
	return p.handshakeCapability(runtime.ProtocolCapabilityCarrierOps)
}

// carrier selects the pack's driving wire, never from proc.exec alone.
func (p *Provider) carrier() runtime.Carrier {
	if p.opsCarrierSelected() {
		return opsCarrier{p}
	}
	return runtime.NewTmuxCarrier(p, execTmuxSession)
}

// The dedicated-wire-op driving helpers back carrier.ops directly, which
// makes their exit 2 a failure (exitTwoIsStrict). Without that declaration,
// the public driving methods (Nudge/Peek/SendKeys/Interrupt/ClearScrollback)
// try the tmux carrier over the exec op first and fall back to these when the
// runtime does not implement exec (ErrExecUnsupported): a pack that ships
// exec + tmux-in-box is driven over the carrier, while a pack that only
// implements the older dedicated driving ops (the gc-session-k8s reference)
// keeps working unchanged, its exit 2 still the unknown-op no-op. The
// startup readiness + dialog-dismissal subsystem calls the same public methods,
// so it inherits the same carrier-then-fallback behavior. (watch-startup, a
// streaming op the request/response exec connection cannot carry, remains a
// direct wire op.)
func (p *Provider) nudgeOp(ctx context.Context, name string, content []runtime.ContentBlock) error {
	message := runtime.FlattenText(content)
	if message == "" {
		return nil
	}
	return p.runDrivingOp(ctx, []byte(message), "nudge", name)
}

// peekOp runs the `peek` op. A v2-ready script's exit 66
// ([runtime.ExitCodeNoScreen]) answers "no screen" (no box, or a dead box
// whose screen is gone): an empty screen with no error, for every caller, so
// a start whose agent exits while its startup dialogs are read sees a blank
// screen, not a failed start.
func (p *Provider) peekOp(ctx context.Context, name string, lines int) (string, error) {
	out, err := p.runWithContext(ctx, p.timeout, nil, "peek", name, strconv.Itoa(lines))
	var e *opExitError
	if errors.As(err, &e) && e.code == runtime.ExitCodeNoScreen && p.v2Ready() {
		return "", nil
	}
	return out, err
}

// sendKeysOp, interruptOp and clearScrollbackOp, like nudgeOp, read the
// pack's typed outcome under input-outcome (runDrivingOp).
func (p *Provider) sendKeysOp(ctx context.Context, name string, keys ...string) error {
	return p.runDrivingOp(ctx, nil, append([]string{"send-keys", name}, keys...)...)
}

func (p *Provider) interruptOp(ctx context.Context, name string) error {
	return p.runDrivingOp(ctx, nil, "interrupt", name)
}

func (p *Provider) clearScrollbackOp(ctx context.Context, name string) error {
	return p.runDrivingOp(ctx, nil, "clear-scrollback", name)
}

// Interrupt sends a soft interrupt through the selected carrier. Without a
// declaration it tries tmux over exec, then interrupt on ErrExecUnsupported.
func (p *Provider) Interrupt(name string) error {
	if p.opsCarrierSelected() {
		return p.carrier().Interrupt(context.Background(), name)
	}
	if err := p.carrier().Interrupt(context.Background(), name); !errors.Is(err, runtime.ErrExecUnsupported) {
		return err
	}
	return p.interruptOp(context.Background(), name)
}

// IsRunning checks if the session is alive: script is-running <name>
// Returns true only if stdout is "true". Errors → false. An identical read
// within the read cache's TTL answers from the cache (read_cache.go).
func (p *Provider) IsRunning(name string) bool {
	running, _ := parseIsRunning(p.cachedRun(nil, "is-running", name))
	return running
}

// boxOccupancy reports whether a box holds name, and whether there was an
// answer. On a v2-ready pack it is `observe`: a live or dead box is
// occupied, absent is vacant, and unknown has no answer. Otherwise it is
// isRunningOp.
//
// A caller deciding whether it may destroy the box needs the distinction:
// "no" authorizes a teardown, "I don't know" must not.
func (p *Provider) boxOccupancy(name string) (occupied, definite bool) {
	o := p.readOccupancy(name)
	return o.occupied, o.definite
}

// occupancy is one read of whether a box holds a name: occupied by a live
// or a dead box, live only by a running one, and definite when the pack
// answered.
type occupancy struct {
	occupied, live, definite bool
}

// holdsNoLiveBox reports a definite answer that no running box holds the
// name: it is vacant, or held only by a dead box.
func (o occupancy) holdsNoLiveBox() bool {
	return o.definite && !o.live
}

// readOccupancy reads boxOccupancy's answer, telling a running box from a
// dead one where the pack can: on a v2-ready pack from `observe`; otherwise
// `is-running`, whose true is taken as a live box.
func (p *Provider) readOccupancy(name string) occupancy {
	if p.v2Ready() {
		o, err := p.observe(context.Background(), name, nil)
		if err != nil {
			return occupancy{}
		}
		return occupancy{occupied: o.present(), live: o.state == stateRunning, definite: true}
	}
	running, definite := p.isRunningOp(name)
	return occupancy{occupied: running, live: running, definite: definite}
}

// holdsNoLiveBox reports whether the pack definitely reports no live box
// holding name: vacant, or held by a dead box, which a start recycles. A
// failed read reports nothing: the name may be held by a live session.
func (p *Provider) holdsNoLiveBox(name string) bool {
	return p.readOccupancy(name).holdsNoLiveBox()
}

// isRunningOp asks `is-running <name>` and reports both the answer and
// whether there was one. Only a literal "true" or "false" is an answer; an op
// error, an unknown op (exit 2 on a pack with no is-running), or empty output
// means the adapter could not tell. [Provider.IsRunning] flattens that to a
// bool because its callers only need "treat as not running". Its callers
// decide what gc does to the box, so it always asks the script.
func (p *Provider) isRunningOp(name string) (running, definite bool) {
	return parseIsRunning(p.freshRun(nil, "is-running", name))
}

// parseIsRunning reads an is-running op's result: a literal "true" or
// "false" is a definite answer, anything else none.
func parseIsRunning(out string, err error) (running, definite bool) {
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(out) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// requirePresent reports a session the pack can tell is gone as an error
// wrapping [runtime.ErrSessionNotFound], so a driving call to it is never
// reported delivered. On a v2-ready pack it reads `observe`: an absent or
// dead box is gone, and a failed read wraps [runtime.ErrRuntimeUnavailable].
// Otherwise it asks `is-running`, and only a definite "false" is gone; a pack
// that cannot tell is let through, as before.
//
// The seam-backed driving verbs call it; the raw driving methods do not,
// because the startup dialog loops drive a box through them.
func (p *Provider) requirePresent(name string) error {
	if p.v2Ready() {
		o, err := p.observe(context.Background(), name, nil)
		if err != nil {
			return fmt.Errorf("session %q: %w", name, err)
		}
		if o.state != stateRunning {
			return fmt.Errorf("session %q: %w", name, runtime.ErrSessionNotFound)
		}
		return nil
	}
	if running, definite := p.isRunningOp(name); definite && !running {
		return fmt.Errorf("session %q: %w", name, runtime.ErrSessionNotFound)
	}
	return nil
}

// IsAttached reports terminal attachment via `script is-attached <name>`
// when the executable declared the report-attachment capability in its
// protocol handshake; otherwise it is always false. Op errors read as
// not attached; [Provider.IsAttachedWithError] keeps them.
func (p *Provider) IsAttached(name string) bool {
	attached, err := p.IsAttachedWithError(name)
	return attached && err == nil
}

// Attach connects the terminal to the session: script attach <name>
func (p *Provider) Attach(name string) error {
	return p.runWithTTY("attach", name)
}

// ProcessAlive checks for a live agent process: script process-alive <name>
// Process names are sent on stdin, one per line.
// Returns true if processNames is empty (per interface contract).
func (p *Provider) ProcessAlive(name string, processNames []string) bool {
	if len(processNames) == 0 {
		return true
	}
	stdin := []byte(strings.Join(processNames, "\n"))
	out, err := p.cachedRun(stdin, "process-alive", name)
	if err != nil {
		return false
	}
	// A runtime that does not implement process-alive answers exit 2, which run
	// maps to empty output. Treat unimplemented/unknown as ALIVE (liveness for
	// such runtimes is gated by IsRunning) — never as a spurious "dead" that
	// would make ObserveLiveness reap a live session. Only an explicit "false"
	// reports a dead agent.
	s := strings.TrimSpace(out)
	return s == "" || s == "true"
}

// Nudge delivers content and submits through the selected carrier. Without a
// declaration it tries tmux over exec, then nudge on ErrExecUnsupported.
// Empty content is a no-op.
func (p *Provider) Nudge(name string, content []runtime.ContentBlock) error {
	if p.opsCarrierSelected() {
		return p.carrier().Nudge(context.Background(), name, content)
	}
	if err := p.carrier().Nudge(context.Background(), name, content); !errors.Is(err, runtime.ErrExecUnsupported) {
		return err
	}
	return p.nudgeOp(context.Background(), name, content)
}

// SetMeta stores a key-value pair: script set-meta <name> <key>
// The value is sent on stdin.
func (p *Provider) SetMeta(name, key, value string) error {
	_, err := p.run([]byte(value), "set-meta", name, key)
	return err
}

// GetMeta retrieves a metadata value: script get-meta <name> <key>
// Returns ("", nil) if stdout is empty. An identical read within the read
// cache's TTL answers from the cache.
func (p *Provider) GetMeta(name, key string) (string, error) {
	return p.cachedRun(nil, "get-meta", name, key)
}

// RemoveMeta removes a metadata key: script remove-meta <name> <key>
func (p *Provider) RemoveMeta(name, key string) error {
	_, err := p.run(nil, "remove-meta", name, key)
	return err
}

// Peek reads the last lines through the selected carrier, all scrollback when
// lines <= 0. Without a declaration it tries tmux over exec, then peek only
// on ErrExecUnsupported.
func (p *Provider) Peek(name string, lines int) (string, error) {
	if p.opsCarrierSelected() {
		return p.carrier().Peek(context.Background(), name, lines)
	}
	out, err := p.carrier().Peek(context.Background(), name, lines)
	if errors.Is(err, runtime.ErrExecUnsupported) {
		return p.peekOp(context.Background(), name, lines)
	}
	return out, err
}

// ListRunning returns sessions matching a prefix: script list-running <prefix>
// Returns one name per stdout line. Empty stdout → empty slice (not nil).
// A v2-ready pack lists through `inventory` instead (listInventory).
func (p *Provider) ListRunning(prefix string) ([]string, error) {
	if p.v2Ready() {
		names, _, err := p.ListInventory(prefix)
		return names, err
	}
	out, err := p.run(nil, "list-running", prefix)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return []string{}, nil
	}
	return strings.Split(out, "\n"), nil
}

// ClearScrollback clears the selected carrier's scrollback. Without a
// declaration it tries tmux over exec, then clear-scrollback only on
// ErrExecUnsupported.
func (p *Provider) ClearScrollback(name string) error {
	if p.opsCarrierSelected() {
		return p.carrier().ClearScrollback(context.Background(), name)
	}
	if err := p.carrier().ClearScrollback(context.Background(), name); !errors.Is(err, runtime.ErrExecUnsupported) {
		return err
	}
	return p.clearScrollbackOp(context.Background(), name)
}

// CheckImage verifies that a container image exists locally by invoking:
// script check-image <image>. Non-container providers return exit 2 (unknown
// operation), which runWithTimeout treats as success — making this a safe
// no-op for tmux-only setups.
func (p *Provider) CheckImage(image string) error {
	_, err := p.run(nil, "check-image", image)
	return err
}

// CopyTo copies src into the named session at relDst: script copy-to <name> <src> <relDst>
// Best-effort: returns nil on error.
func (p *Provider) CopyTo(name, src, relDst string) error {
	_, err := p.run(nil, "copy-to", name, src, relDst)
	return err
}

// SendKeys sends bare keystrokes through the selected carrier, for dialog
// dismissal and other non-text input. Without a declaration it tries tmux
// over exec, then send-keys only on ErrExecUnsupported.
func (p *Provider) SendKeys(name string, keys ...string) error {
	if p.opsCarrierSelected() {
		return p.carrier().SendKeys(context.Background(), name, keys...)
	}
	if err := p.carrier().SendKeys(context.Background(), name, keys...); !errors.Is(err, runtime.ErrExecUnsupported) {
		return err
	}
	return p.sendKeysOp(context.Background(), name, keys...)
}

// RunLive re-applies session_live commands. For exec providers, runs
// commands via the adapter script. Best-effort: returns nil on failure.
func (p *Provider) RunLive(_ string, _ runtime.Config) error {
	return nil // exec providers don't support live re-apply yet
}

// Capabilities reports exec provider capabilities as declared by the
// executable's protocol handshake (zero capabilities for scripts without
// a `protocol` op, or when the handshake failed — the failure stays
// observable via Protocol).
func (p *Provider) Capabilities() runtime.ProviderCapabilities {
	return runtime.ProviderCapabilities{
		CanReportAttachment: p.handshakeCapability(runtime.ProtocolCapabilityReportAttachment),
		CanReportActivity:   p.handshakeCapability(runtime.ProtocolCapabilityReportActivity),
		CanStream:           p.handshakeCapability(runtime.ProtocolCapabilityProcStream),
		CanAttachTTY:        p.handshakeCapability(runtime.ProtocolCapabilityTTYAttach),
	}
}

// SleepCapability reports the idle-sleep capability the pack's handshake
// supports. Full idle sleep needs report-activity, report-attachment,
// idle-boundary and either carrier.ops or the default carrier's proc.exec.
// WaitForIdle reads through the selected carrier.
// Every other pack keeps the timed-only floor. The floor is never disabled:
// non-interactive sleep and the queued-nudge poller rely on timed-only for
// exec runtimes that report no activity.
func (p *Provider) SleepCapability(string) runtime.SessionSleepCapability {
	if p.idleBoundaryDeclared() {
		return runtime.SessionSleepCapabilityFull
	}
	return runtime.SessionSleepCapabilityTimedOnly
}

// GetLastActivity returns the last activity time: script get-last-activity <name>
// Expects RFC3339 on stdout, or empty for unsupported. Malformed → zero time.
// An identical read within the read cache's TTL answers from the cache.
func (p *Provider) GetLastActivity(name string) (time.Time, error) {
	out, err := p.cachedRun(nil, "get-last-activity", name)
	if err != nil {
		return time.Time{}, err
	}
	if out == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, out)
	if err != nil {
		// Malformed timestamp → zero time, no error.
		return time.Time{}, nil
	}
	return t, nil
}

// Provider implements the optional connection primitive.
var (
	_ runtime.ExecProvider                = (*Provider)(nil)
	_ runtime.RelaunchProvider            = (*Provider)(nil)
	_ runtime.SleepCapabilityProvider     = (*Provider)(nil)
	_ runtime.IdleWaitProvider            = (*Provider)(nil)
	_ runtime.AttachmentObserverWithError = (*Provider)(nil)
	_ runtime.IdleProbeBudgetProvider     = (*Provider)(nil)

	_ runtime.LivenessObserverWithError = (*Provider)(nil)
	_ runtime.FreshByConstruction       = (*Provider)(nil)
	_ runtime.IdentityObserver          = (*Provider)(nil)
	_ runtime.SessionObjectKiller       = (*Provider)(nil)
	_ runtime.V2ReadinessReporter       = (*Provider)(nil)
	_ runtime.InventoryProvider         = (*Provider)(nil)
	_ runtime.InventoryGate             = (*Provider)(nil)
	_ runtime.ListingAttestation        = (*Provider)(nil)
	_ runtime.InventoryLister           = (*Provider)(nil)
)

// Exec runs argv inside the session via the RPP `exec` op and implements
// [runtime.ExecProvider]. argv is POSIX shell-quoted onto the op's stdin (the
// v0 wire op carries the command on stdin and the runtime runs it, e.g. via
// `sh -c "$(cat)"`), and the op's exit code is the command's exit code. A
// runtime whose script does not implement exec (exit 2) yields
// [runtime.ErrExecUnsupported] when proc.exec is undeclared. The default
// carrier's driving methods then fall back to dedicated wire ops. carrier.ops
// selects those ops directly, independently of this connection.
//
// Because the v0 `exec` op uses stdin for the command itself, the command's
// own stdin is not separately available; the driving ops reproduced over Exec
// (tmux send-keys / capture-pane / …) do not need it.
func (p *Provider) Exec(ctx context.Context, name string, argv []string) ([]byte, int, error) {
	if p.execUnsupported.Load() {
		return nil, 0, fmt.Errorf("%w: %s exec %s", runtime.ErrExecUnsupported, p.script, name)
	}
	command := shellQuote(argv)
	// A command in the box may change what the plain reads answer (a
	// launch, keys to the agent), so it clears the read cache like a write.
	p.reads.invalidate()
	defer p.reads.invalidate()
	env := p.opEnv()
	cmdCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, p.script, "exec", name)
	if err := execenv.CheckBatchFileArgs(cmd); err != nil {
		return nil, -1, fmt.Errorf("exec provider exec: %w", err)
	}
	cmd.Env = withDeadline(cmdCtx, env)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Stdin = strings.NewReader(command)

	err := cmd.Run()
	if err != nil {
		// A context timeout/cancellation kills the process, so cmd.Run reports
		// an *ExitError (signal: killed) with a -1 code. Classify that as a
		// transport failure BEFORE reading any exit code, so a timed-out op is
		// never misreported as a clean command result.
		if cmdCtx.Err() != nil {
			return nil, -1, fmt.Errorf("exec provider %s exec %s: %w", p.script, name, cmdCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if exitErr.ExitCode() == 2 {
				// Exit 2 is overloaded: the RPP "unknown op" sentinel AND a
				// possible in-box command exit (the exec op forwards the command's
				// exit code). A runtime that DECLARES the exec connection in its
				// handshake implements the op, so exit 2 is the command's own exit
				// code; only an UNDECLARED runtime means "op unimplemented" — fall
				// back to the dedicated driving ops. Only a successful
				// handshake's answer is remembered: a failed one reads as
				// undeclared until its retry, and remembering that would pin
				// a proc.exec pack to the dedicated ops for the provider's life.
				info, herr := p.Protocol()
				if herr == nil && info.Has(runtime.ProtocolCapabilityConnectionExec) {
					return stdout.Bytes(), 2, nil
				}
				if herr == nil {
					p.execUnsupported.Store(true)
				}
				return nil, 0, fmt.Errorf("%w: %s exec %s", runtime.ErrExecUnsupported, p.script, name)
			}
			// A non-zero (non-2) exit is the command's own result, not a
			// transport failure: return the output and the code, no error.
			return stdout.Bytes(), exitErr.ExitCode(), nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, -1, fmt.Errorf("exec provider %s exec %s: %s", p.script, name, msg)
	}
	return stdout.Bytes(), 0, nil
}

// shellQuote renders argv as a single POSIX shell command string (each
// argument single-quoted, embedded single quotes escaped as '\”), so a
// runtime's `exec` handler can run it verbatim via `sh -c`.
func shellQuote(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
