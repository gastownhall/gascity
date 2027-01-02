// Package tmux provides a wrapper for tmux session operations via subprocess.
package tmux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// Provenance: This file was copied from github.com/steveyegge/gastown
// internal/tmux/tmux.go at upstream/main a4387800b619 (2026-02-22).
// External dependencies on gastown's config, constants, and telemetry
// packages were inlined. See issue/PR references in comments for history.

// ---------------------------------------------------------------------------
// Inlined constants from gastown/internal/constants.
// These preserve the exact values from the original to avoid subtle behavioral
// regressions (timing, debounce, shell detection).
// ---------------------------------------------------------------------------

const pollInterval = 100 * time.Millisecond

// grok's TUI treats Escape as "clear input"/mode-toggle, so synthesizing an
// Escape between the pasted prompt and the submit Enter (the default for
// non-listed providers) prevents the Enter from submitting — the worker then
// idles at grok's welcome screen forever. Skip the pre-Enter Escape for grok
// (like the other send-keys-driven TUIs). See ga-3xu / grok-engagement follow-up.
// The list doubles as a process-name fallback when the pane lacks a
// GC_PROVIDER env var; mimocode's binary names differ from its provider
// name ("mimo" wrapper, ".mimocode" compiled child), so both are listed
// alongside the family name.
var providersSkippingEscapeBeforeEnter = []string{"claude", "codex", "copilot", "cursor", "gemini", "grok", "kimi", "mimocode", "mimo", ".mimocode", "opencode", "pi", "antigravity"}

// defaultNudgeSubmitKeySequence is the ordered tmux key names sent, in
// order, to submit a pasted nudge for a provider family with no explicit
// entry in nudgeSubmitKeySequences. A single "Enter" is the historical,
// still-correct behavior for every family this fork has verified.
var defaultNudgeSubmitKeySequence = []string{"Enter"}

// nudgeSubmitKeySequences declares, per provider family, the ordered tmux
// key names sent (via sendNudgeSubmitSequence) to submit a pasted nudge —
// the "declarative per-provider nudge submit-key sequence" design from
// upstream gastownhall/gascity#4706. A family with no entry here gets
// defaultNudgeSubmitKeySequence.
//
// #4706 was filed against a k8s codex agent whose first turn never started:
// codex's TUI buffers a send-keys burst as a paste, so a lone trailing Enter
// is swallowed as a composer newline rather than treated as submit — codex's
// actual submit sequence is Escape then Enter, which is the codex entry below.
//
// Exactly ONE Escape reaches a codex pane, and that is load-bearing. codex stays
// in providersSkippingEscapeBeforeEnter, so the pre-submit Escape at step 3 of
// NudgeSession is skipped and this entry supplies the only one; sending both
// would put Escape-Escape into the pane, which codex binds to
// backtrack/edit-previous rather than to submit. Declaring it here (instead of
// dropping codex from the skip list, which would produce the same two keystrokes
// today) also keeps the pair RETRYABLE as a unit: sendNudgeSubmitSequence is what
// the submit-confirm loop and the best-effort fallback re-send. Only the FIRST
// submit of a nudge carries the whole sequence; every retry sends the commit
// key alone (nudgeSubmitRetryKeySequence), so a retry's Escape cannot fuse with
// its Enter into Alt+Enter, a newline, when codex's input loop stalls between
// the two sends (ga-oqhooe).
//
// This table does NOT yet contain an entry for the claude-specific stall
// this patch was scoped to fix (ra-oudpha finding-3 / gascity#5012, #5013's
// "LIVE RESIDUAL": a claude TUI composer left with pasted-but-unsubmitted
// text even after the unconfirmed-submit and clear-before-paste fixes
// landed). Investigation (see ra-oudpha comments) could not identify a wrong
// key as the cause — #4706 itself specifies claude's default submit
// sequence as plain Enter, which is what this fork already sends, and the
// live specimens showed text sitting visibly unsubmitted (not a
// silently-succeeded-but-unconfirmed false negative), ruling out a busy-
// indicator detection gap as the explanation too. Pinning the actual cause
// needs a live trace this fork-patch pass does not have access to (the city
// this bead is scoped against is live and read-only for this pass). Once
// traced, the fix — whatever key sequence or timing claude's TUI turns out
// to need — is a single entry in this table plus a test, not a rewrite of
// NudgeSession.
var nudgeSubmitKeySequences = map[string][]string{
	"codex": {"Escape", "Enter"},
}

// nudgeSubmitRetryKeySequence returns the keys a retried submit sends: the
// sequence's final (commit) key alone. The leading keys of a multi-key
// sequence are separated from the commit key by a blind sender-side gap
// (nudgeSubmitKeySettle); a stalled TUI input loop reads Escape and Enter
// arriving together as Alt+Enter, a newline that leaves the draft staged. A
// lone Enter submits that staged draft, so a retry drops the leading keys.
// A single-key sequence is its own commit key and comes back unchanged, and
// an empty one stays empty. seq is not modified.
func nudgeSubmitRetryKeySequence(seq []string) []string {
	if len(seq) == 0 {
		return seq
	}
	return []string{seq[len(seq)-1]}
}

// nudgeSubmitKeySequenceForFamily returns the declared submit key sequence
// for a provider family, or defaultNudgeSubmitKeySequence when the family
// has no explicit entry.
func nudgeSubmitKeySequenceForFamily(family string) []string {
	if seq, ok := nudgeSubmitKeySequences[family]; ok {
		return seq
	}
	return defaultNudgeSubmitKeySequence
}

// submitSequenceInterrupts reports whether a submit key sequence carries a key
// that interrupts a running turn when it reaches a busy pane: Escape (Codex
// reads it as cancel, which is why its submit leads with it) or Ctrl-C. Enter
// alone does not; a busy Claude pane queues the message instead.
func submitSequenceInterrupts(keys []string) bool {
	for _, key := range keys {
		switch key {
		case "Escape", "Esc", "C-c":
			return true
		}
	}
	return false
}

// refuseInterruptingSubmitWhileBusy returns an error wrapping
// runtime.ErrSessionBusy when session's agent pane shows a running turn and its
// provider's submit sequence would interrupt that turn (see
// submitSequenceInterrupts). It sends no keys. A pane that cannot be resolved
// or read returns nil: the delivery that follows takes its own looks and
// refuses a pane it cannot read.
func (t *Tmux) refuseInterruptingSubmitWhileBusy(session string) error {
	target, err := t.agentInputTarget(session)
	if err != nil {
		return nil
	}
	family := t.nudgeSubmitFamily(target)
	keys := nudgeSubmitKeySequenceForFamily(family)
	if !submitSequenceInterrupts(keys) {
		return nil
	}
	if busy, err := t.turnRunning(target, family); err != nil || !busy {
		return nil
	}
	return fmt.Errorf("%w: session %q is still running a turn and its submit keys (%s) would interrupt it",
		runtime.ErrSessionBusy, session, strings.Join(keys, " "))
}

// Config holds configurable timeouts and intervals for the tmux provider.
// All fields have sensible defaults matching the original hardcoded values.
type Config struct {
	SetupTimeout time.Duration
	// SetupMaxTimeout, when > 0, switches setup/pre_start commands from the
	// fixed SetupTimeout wall-clock deadline to an activity-aware budget:
	// SetupTimeout bounds output silence (idle), SetupMaxTimeout bounds total
	// runtime (runaway ceiling). Zero (the default) keeps the fixed deadline.
	SetupMaxTimeout    time.Duration
	NudgeReadyTimeout  time.Duration
	NudgeRetryInterval time.Duration
	NudgeLockTimeout   time.Duration
	// NudgeIdleTimeout is how long Nudge waits for the agent to become idle
	// before sending the message. This prevents interrupting active tool calls.
	// If the agent doesn't become idle within this timeout, the message is
	// sent anyway (immediate fallback). Set to 0 to disable wait-idle and
	// always send immediately.
	NudgeIdleTimeout time.Duration
	DebounceMs       int
	DisplayMs        int
	// SocketName specifies the tmux socket name for per-city isolation.
	// When set, all tmux commands address a dedicated server: "tmux -L
	// <socket>" normally, or "tmux -S <path>" with the path pinned from
	// $TMUX when the caller is a pane of that same server, so a pane whose
	// TMUX_TMPDIR differs from the controller's still reaches the server
	// hosting it. Empty means use the default tmux server.
	SocketName string
	// RuntimeDir is the city runtime root under which per-session
	// diagnostics are persisted. Production sets it to
	// citylayout.RuntimePath(cityPath), which is "<city>/.gc" -- this doc
	// said ".gc/runtime" and it was wrong, which is the same mistake gc
	// doctor made when it went looking for these artifacts under
	// .gc/runtime/sessions and found a permanently empty directory
	// (dr-6siig HIGH 1). Resolve the subdirectory through
	// citylayout.SessionDiagnosticsDirForRuntimeDir, never by joining a
	// literal. Empty disables the durable capture, so ad-hoc invocations
	// and tests run unchanged.
	RuntimeDir string
	// ProgramStatusBin is the gc-osc7501 companion that program-status
	// capture arms with. Empty resolves it at each arm: next to the running
	// executable, else on PATH. Tests set it to the binary they built.
	ProgramStatusBin string
	// ProgramStatus is the city's [session] program_status switch, the mode
	// every program-status reading is taken under. Off (or empty) reads
	// nothing: the read formats stay today's and every reading is Unread.
	ProgramStatus runtime.ProgramStatusMode
	// ComparisonSink receives the shadow-mode comparisons the leaf's
	// decision points record. It is used only while the live switch
	// (ProgramStatus, or the one SetProgramStatusMode published) is shadow;
	// nil records nothing. It must not block.
	ComparisonSink runtime.ProgramStatusComparisonSink
	// ComparisonEnabled, when set, reports whether the process records
	// comparisons at all right now. While it reports false the leaf shadows
	// nothing (no comparison and no read taken for one), as under off: a
	// short-lived process that only observes sessions decides nothing a
	// comparison could measure. Nil records whenever the switch is shadow.
	ComparisonEnabled func() bool
	// ComparisonFollowUps reports whether the process lives long enough to
	// follow a timed point's comparison past its decision. Nil, or false,
	// records each decision-time verdict untimed with no follow-up: a
	// short-lived CLI process may exit before a follow-up ends, and a
	// comparison it never hands over is lost without a count.
	ComparisonFollowUps func() bool
	// ComparisonWork, when set, is called as each piece of background shadow
	// work starts and returns the call that ends it, so an exiting process
	// can wait for the comparisons still being judged.
	ComparisonWork func() (done func())
}

// SessionLimits is the reloadable subset of Config. Socket identity and the
// runtime directory remain bound to the original server.
type SessionLimits struct {
	SetupTimeout, SetupMaxTimeout                           time.Duration
	NudgeReadyTimeout, NudgeRetryInterval, NudgeLockTimeout time.Duration
	DebounceMs, DisplayMs                                   int
}

// Limits extracts the initial limits and the values to publish on reload.
func (c Config) Limits() SessionLimits {
	return SessionLimits{
		SetupTimeout: c.SetupTimeout, SetupMaxTimeout: c.SetupMaxTimeout,
		NudgeReadyTimeout: c.NudgeReadyTimeout, NudgeRetryInterval: c.NudgeRetryInterval,
		NudgeLockTimeout: c.NudgeLockTimeout, DebounceMs: c.DebounceMs, DisplayMs: c.DisplayMs,
	}
}

func (t *Tmux) limits() SessionLimits {
	if l := t.liveLimits.Load(); l != nil {
		return *l
	}
	return t.cfg.Limits()
}

// SetSessionLimits atomically replaces the deadlines used by future operations.
func (p *Provider) SetSessionLimits(l SessionLimits) {
	p.tm.liveLimits.Store(&l)
}

// DefaultConfig returns a Config with the original hardcoded values.
func DefaultConfig() Config {
	return Config{
		SetupTimeout:       10 * time.Second,
		NudgeReadyTimeout:  10 * time.Second,
		NudgeRetryInterval: 500 * time.Millisecond,
		NudgeLockTimeout:   30 * time.Second,
		NudgeIdleTimeout:   30 * time.Second,
		DebounceMs:         500,
		DisplayMs:          5000,
	}
}

// supportedShells lists shell binaries that can be detected in tmux panes.
var supportedShells = []string{"bash", "zsh", "sh", "fish", "tcsh", "ksh"}

// Role emoji mapping (used only by SetStatusFormat for status bar display).
var roleEmoji = map[string]string{
	"mayor":        "🎩",
	"deacon":       "🐺",
	"witness":      "🦉",
	"refinery":     "🏭",
	"crew":         "👷",
	"polecat":      "😺",
	"coordinator":  "🎩",
	"health-check": "🐺",
}

// ---------------------------------------------------------------------------
// Minimal types inlined from gastown/internal/config.
// Only the fields actually used by tmux operations are included.
// ---------------------------------------------------------------------------

// RuntimeConfig holds LLM runtime configuration relevant to tmux operations.
// This is a minimal subset of gastown's config.RuntimeConfig — only the fields
// that WaitForRuntimeReady actually reads.
type RuntimeConfig struct {
	Tmux *RuntimeTmuxConfig
}

// RuntimeTmuxConfig controls tmux heuristics for detecting runtime readiness.
type RuntimeTmuxConfig struct {
	ProcessNames      []string // tmux pane commands indicating runtime is running
	ReadyPromptPrefix string   // prompt prefix to detect readiness (e.g., "> ")
	ReadyDelayMs      int      // fixed delay used when prompt detection unavailable
}

// sessionNudgeLocks serializes nudges to the same session.
// This prevents interleaving when multiple nudges arrive concurrently,
// which can cause garbled input and missed Enter keys.
// Uses channel-based semaphores instead of sync.Mutex to support
// timed lock acquisition — preventing permanent lockout if a nudge hangs.
var sessionNudgeLocks sync.Map // map[string]chan struct{}

var pasteBufferSeq uint64

// validSessionNameRe validates session names to prevent shell injection
var validSessionNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// validEnvNameRe is the identifier grammar accepted by the POSIX env utility.
// Unset keys are embedded in the pane's shell command, so accepting anything
// broader would let an inherited map key become shell syntax or an option.
var validEnvNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Common errors
var (
	ErrNoServer           = errors.New("no tmux server running")
	ErrSessionExists      = errors.New("session already exists")
	ErrSessionNotFound    = errors.New("session not found")
	ErrInvalidSessionName = errors.New("invalid session name")
	ErrIdleTimeout        = errors.New("agent not idle before timeout")
	// ErrNudgeSubmitUnconfirmed indicates the submit Enter was handed to tmux
	// but the agent's busy indicator was never observed within budget: the
	// message may be sitting drafted-but-unsubmitted in the pane. Callers
	// that can retry (the nudge queue dispatcher, the idle-claim backstop)
	// must treat this the same as an undelivered nudge: the queue must not
	// ack the item, so it requeues after the normal retry delay and consumes
	// one of its bounded attempts, exactly like any other delivery failure.
	// ga-bwm proved that treating an unconfirmed submit as a clean success is
	// exactly what lets a stalled nudge go undetected for many minutes. It
	// wraps runtime.ErrNudgeDeliveryUnconfirmed: the message may also have
	// been delivered, so a caller that must not deliver twice treats it as
	// possibly delivered.
	ErrNudgeSubmitUnconfirmed = fmt.Errorf("%w: submit Enter delivered to tmux but not confirmed (busy state never observed)", runtime.ErrNudgeDeliveryUnconfirmed)
	// errNudgeSubmitHeld means a nudge typed its message but a running turn
	// held its interrupting submit back for the whole confirm window, and
	// the typed message could not be cleared: it sits in the composer,
	// unsubmitted. No submit was sent, so it is not ErrNudgeSubmitUnconfirmed,
	// and something typed is left, so it is not runtime.ErrSessionBusy.
	// Callers count the attempt as failed.
	errNudgeSubmitHeld = errors.New("nudge typed but its submit was held back and the typed message was not cleared")
	// errPartialPasteDelivery means one or more chunks reached the provider
	// before a later chunk failed. Startup callers must discard that session so
	// reconciliation cannot accept an agent with a truncated role prompt.
	errPartialPasteDelivery = errors.New("nudge: partial paste delivery")
	// ErrNudgeSubmitDeliveredUnobserved indicates the submit Enter reached the
	// pane AND the composer drained, so delivery is proven -- only the busy
	// state OBSERVATION failed (the indicator rendered outside the confirm
	// budget, or never rendered at all). Unlike ErrNudgeSubmitUnconfirmed,
	// callers must NOT retry this: retrying would re-inject a message the
	// session already received, which is the ga-civwyz duplicate-reminder
	// failure mode (up to 5 copies of one reminder, 1201 occurrences in 5
	// days of production logs). It wraps runtime.ErrNudgeDeliveredUnobserved
	// so callers that only know the runtime contract treat it as delivered.
	ErrNudgeSubmitDeliveredUnobserved = fmt.Errorf("%w: submit Enter delivered and composer drained but busy state was never observed", runtime.ErrNudgeDeliveredUnobserved)
	// ErrNudgeSubmitLost indicates the provider's own record proves the
	// message did not land: the turn the submit started ended (Codex's
	// rollout records turn_aborted) before the provider recorded the message
	// as a user turn. A drained composer is then no proof of delivery. It
	// wraps ErrNudgeSubmitUnconfirmed, so callers that retry an unconfirmed
	// submit retry this one too, and none reports it delivered.
	ErrNudgeSubmitLost = fmt.Errorf("%w: the provider ended the turn before it recorded the message", ErrNudgeSubmitUnconfirmed)
	// ErrNudgeSubmitAuthFailed indicates the submit reached the pane, but the
	// pane shows a provider auth banner. Unlike ErrNudgeSubmitUnconfirmed this
	// is NOT retryable -- every resend dies on the same banner, and requeueing
	// burns bounded attempts against an account that cannot recover
	// in-process. It deliberately wraps neither ErrNudgeSubmitUnconfirmed nor
	// a runtime delivery sentinel, so no startup retry ladder picks it up and
	// the startup nudge fails the start instead of warning. The queued-nudge
	// drain in cmd/gc is not a startup ladder: it requeues this error like any
	// other failed delivery, charging one bounded attempt each time. The
	// session needs re-auth and a restart.
	ErrNudgeSubmitAuthFailed = errors.New("nudge: submit Enter delivered to tmux but pane shows a provider auth failure")
	// ErrServerDegraded indicates the tmux server bound to SocketName is
	// reachable on the filesystem but unresponsive. Creating a new session
	// in this state would let tmux's own (very short) liveness probe time
	// out and fall through to unlink+bind, spawning a parallel server on
	// the same socket path and orphaning every existing session on the
	// original server. Callers should surface this to the user instead of
	// proceeding — see issue ga-h9z.
	ErrServerDegraded = errors.New("tmux server degraded: refusing new-session to avoid socket clobber")
)

// ErrNoCurrentTarget is tmux's reply when the server IS alive but holds no
// sessions (exit-empty off — gc's configured default). It wraps ErrNoServer so
// existing idempotent-teardown callers are unchanged; only the new-session
// preflight distinguishes it.
var ErrNoCurrentTarget = fmt.Errorf("%w: no current target", ErrNoServer)

const (
	hiddenAttachReadyTimeout = 2 * time.Second
	hiddenAttachMaxLifetime  = 20 * time.Second
	hiddenAttachPollInterval = 50 * time.Millisecond
	maxSendKeysLiteralLen    = 4096
	// Copilot CLI converts any single paste larger than 20 KiB into a
	// workspace attachment. Keep each paste below that provider boundary and
	// separate consecutive paste events so its TUI does not coalesce them.
	copilotMaxPasteBytes   = 16 * 1024
	copilotPasteChunkDelay = 500 * time.Millisecond
)

// tmuxSubprocessTimeout caps the wall-clock time any single tmux subprocess
// invocation may run before the kernel SIGKILLs it. Bounds the shutdown path
// against wedged tmux servers and FD/inode-exhausted hosts where fork()
// blocks. Test-overridable; production value is 30s.
var tmuxSubprocessTimeout = 30 * time.Second

// newSessionProbeTimeout bounds the pre-flight has-session probe used by
// NewSession variants to detect a degraded server before tmux's own short
// liveness check fires. Must be short enough that a wedged server fails fast
// and BAILs (preventing socket clobber per ga-h9z), but long enough that a
// healthy-but-slow server still responds. Test-overridable.
var newSessionProbeTimeout = 2 * time.Second

// probeSessionName is the bogus target used by probeServerAlive's has-session
// call. A healthy server replies "session not found"; a dead server replies
// "no server running" / "error connecting to"; a degraded server hangs or
// returns something else. The name is deliberately unrouteable.
const probeSessionName = "__gascity_probe__"

// validateSessionName checks that a session name contains only safe characters.
// Returns ErrInvalidSessionName if the name contains dots, colons, or other
// characters that cause tmux to silently fail or produce cryptic errors.
func validateSessionName(name string) error {
	if name == "" || !validSessionNameRe.MatchString(name) {
		return fmt.Errorf("%w %q: must match %s", ErrInvalidSessionName, name, validSessionNameRe.String())
	}
	return nil
}

// sessionTarget returns the exact target-session form of a bare session name.
// tmux resolves a bare -t name by unique prefix, so once "worker-1" has exited
// "-t worker-1" names a live "worker-10"; the "=" prefix disables that. Pane
// ids ("%5") and already-qualified targets pass through unchanged, except a
// resolved agent pane ("=name:@W.%P", see agentPaneTarget), which names its
// session exactly as "=name".
func sessionTarget(name string) string {
	if session, ok := fencedPaneSession(name); ok {
		return "=" + session
	}
	if !validSessionNameRe.MatchString(name) {
		return name
	}
	return "=" + name
}

// fencedPaneSession returns the session of a resolved agent pane target
// ("=name:@W.%P").
func fencedPaneSession(target string) (string, bool) {
	rest, ok := strings.CutPrefix(target, "=")
	if !ok {
		return "", false
	}
	session, pane, ok := strings.Cut(rest, ":@")
	if !ok || !validSessionNameRe.MatchString(session) || !strings.Contains(pane, ".%") {
		return "", false
	}
	return session, true
}

// paneTarget is [sessionTarget] for commands whose -t is a target-window or
// target-pane. The trailing ":" is required: tmux 3.4 still prefix-matches
// "=name" in that position, and only "=name:" is exact.
func paneTarget(name string) string {
	if !validSessionNameRe.MatchString(name) {
		return name
	}
	return "=" + name + ":"
}

// executor runs tmux subprocess commands.
// Abstracted for unit testing of argument construction (socket flags, etc.).
type executor interface {
	execute(args []string) (string, error)
	executeCtx(ctx context.Context, args []string) (string, error)
}

// realExecutor runs actual tmux subprocesses.
type realExecutor struct{}

// tmuxWaitDelay bounds how long a tmux subprocess's output pipes may stay
// open after the client exits (or its context ends). The tmux client hands
// its stdio to the server over SCM_RIGHTS, so a stopped or wedged server can
// hold the write end of our pipe forever; without a WaitDelay, Wait then never
// returns, the StateCache refresh never leaves its singleflight, and every
// IsRunning and liveness caller blocks behind it.
const tmuxWaitDelay = 2 * time.Second

// newTmuxCommand builds a tmux subprocess capturing stdout and stderr, with
// tmuxWaitDelay set.
func newTmuxCommand(ctx context.Context, args []string, stdout, stderr *bytes.Buffer) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "tmux", args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = tmuxWaitDelay
	return cmd
}

func (realExecutor) execute(args []string) (string, error) {
	return realExecutor{}.executeCtx(context.Background(), args)
}

// executeCtx runs one tmux invocation. On failure it returns no output; output
// printed before the failure (a command list's earlier commands) travels in
// the error as a *tmuxOutputError.
func (realExecutor) executeCtx(ctx context.Context, args []string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := newTmuxCommand(ctx, args, &stdout, &stderr)
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		err = wrapError(err, stderr.String(), args)
		if out != "" {
			err = &tmuxOutputError{Stdout: out, Err: err}
		}
		return "", err
	}
	return out, nil
}

// Tmux wraps tmux operations.
type Tmux struct {
	liveLimits           atomic.Pointer[SessionLimits]
	cfg                  Config
	exec                 executor
	interactionDedup     *approvalDedup
	interactionDedupOnce sync.Once
	hiddenAttachMu       sync.Mutex
	hiddenAttachClients  map[string]*hiddenAttachClient
	hiddenAttachSeq      atomic.Uint64

	// pokeMu guards pokes, which tracks gc's own send-keys per session so
	// GetSessionActivity can discount activity that is only our poke's echo
	// (see discountPokeActivity).
	pokeMu sync.Mutex
	pokes  map[string]pokeInfo

	// agentSlice wraps pane commands in a transient systemd user scope when
	// GC_AGENT_SLICE is set (see AgentSliceEnv in agent_slice.go).
	agentSlice agentSliceWrapper

	// capture is the program-status capture capability gate (see
	// program_capture.go).
	capture captureGate
	// programStatus is the live program-status switch: nil until
	// SetProgramStatusMode first publishes one, and then it overrides
	// cfg.ProgramStatus (see program_capture.go).
	programStatus atomic.Pointer[runtime.ProgramStatusMode]

	// shadow is the program-status shadow mode's soft state (see
	// program_status_shadow.go).
	shadow programShadow
	// handbacks are the startup nudges Starts left undelivered behind a
	// program-reported dialog, for their callers to take (see
	// program_status_decide.go).
	handbacks startupHandbacks
	// dialogs is each session's dialog watch, kept from parser captures
	// while the program-status switch is not off (see
	// program_status_pending.go).
	dialogs programDialogs

	// serverSocketObserver observes the server socket only after tmux reports
	// ErrNoServer, during the new-session preflight or a liveness observation
	// (serverConfirmedDead). Nil selects the production observer; tests inject
	// a deterministic observation without opening a socket.
	serverSocketObserver func(context.Context, string) error

	// namedSocketLstat observes a named socket before an attach. Nil selects
	// the production filesystem observation.
	namedSocketLstat func(context.Context, string) (namedSocketObservation, error)

	// certifiedPaneTerminator terminates each process plan captured by
	// KillSessionWithCertifiedPaneProcessesExcluding. Nil selects
	// terminateProcessKillPlan; tests inject a recorder to observe when
	// termination happens without signaling real processes.
	certifiedPaneTerminator func(processKillPlan) error

	// backgroundStopSleep pauses between the steps of closing the background
	// work an interrupted turn left running (stopCodexBackgroundTerminals,
	// stopClaudeBackgroundShells). Nil selects sleepWithContext; tests inject
	// one so the pauses take no wall time.
	backgroundStopSleep func(context.Context, time.Duration) error

	// codexRolloutHeld returns the one Codex rollout the process tree rooted
	// at a pane's PID holds open, or "" (see heldCodexRollout). Nil selects
	// heldCodexRollout; tests inject one so no live process table is read.
	codexRolloutHeld func(panePID int) string

	// paneHeldFiles returns the files the process tree rooted at a pane's
	// PID holds open (see paneTreeHeldFiles). Nil selects paneTreeHeldFiles;
	// tests inject one so no live process table is read.
	paneHeldFiles func(panePID int) ([]string, error)

	// heldFileOwned reports whether a held file is a regular file the
	// current user owns (see ownedRegularFile), the only files HeldFiles
	// names. Nil selects ownedRegularFile; tests inject one.
	heldFileOwned func(path string) bool

	// snapshotFailures rate-limits the log of the one-shot pane probes'
	// failed process-table snapshots (see readProcessSnapshot).
	snapshotFailures processSnapshotFailureLog

	// subtreeWalks bounds the pane-subtree walks of this Tmux's probes. Nil
	// selects paneSubtrees, the process's; tests inject one.
	subtreeWalks *paneSubtreeWalks

	// subtreeFailures rate-limits the log of the one-shot pane probes'
	// failed pane-subtree walks (see paneSubtree).
	subtreeFailures processSnapshotFailureLog

	// programArms stamps each capture arm this Tmux runs, so a tap armed
	// after the state cache's process table was scanned reads unknown
	// liveness rather than reader_lost (see programArmStamps).
	programArms programArmStamps
}

// pokeInfo records a gc-initiated send-keys ("poke", e.g. a wake or nudge) to a
// session: when it happened, and the genuine session activity observed just
// before it.
type pokeInfo struct {
	at    time.Time // when gc sent the keystrokes
	prior time.Time // genuine GetSessionActivity immediately before the poke
}

// poke is pk in the shared discount's terms. The local tmux server stamps
// activity on gc's own clock, so at locates the echo (Echo stays zero).
func (pk pokeInfo) poke() runtime.Poke {
	return runtime.Poke{At: pk.at, Prior: pk.prior}
}

const (
	// pokeEcho is the window within which raw tmux activity is treated as the
	// poke's own keystroke echo rather than agent output.
	pokeEcho = runtime.PokeEcho
	// pokeGrace is how long a just-poked agent still counts as active, so a
	// responsive agent about to reply is not flipped to idle. After it elapses
	// with no agent output, the poke is discounted.
	pokeGrace = runtime.PokeGrace
)

type hiddenAttachClient struct {
	cancel context.CancelFunc
	done   chan error
	stdin  io.WriteCloser
	// channel is the per-attach tmux wait-for channel signaled by this
	// client's client-attached hook. Empty when the hook could not be armed,
	// in which case readiness falls back to polling.
	channel string
	writeMu sync.Mutex
}

// NewTmux creates a new Tmux wrapper with default configuration.
func NewTmux() *Tmux {
	return &Tmux{cfg: DefaultConfig(), exec: realExecutor{}}
}

// NewTmuxWithConfig creates a new Tmux wrapper with the given configuration.
func NewTmuxWithConfig(cfg Config) *Tmux {
	return &Tmux{cfg: cfg, exec: realExecutor{}}
}

func (t *Tmux) approvalDedup() *approvalDedup {
	t.interactionDedupOnce.Do(func() {
		t.interactionDedup = &approvalDedup{lastHash: make(map[string]string)}
	})
	return t.interactionDedup
}

// runCtx executes a tmux command with a context. The caller-supplied
// context is composed with tmuxSubprocessTimeout so a wedged tmux server
// or fork-blocked host cannot hang the call indefinitely. When the parent
// already has an earlier deadline, that earlier deadline wins.
//
// Inside a fenced operation (see Provider.fenced) every pane input command
// (send-keys, paste-buffer) runs through the operation's guard instead, so
// it lands only in the incarnation the fence names. Outside one, an input
// command runs under context.Background(), as it always has (FI7): a
// caller's canceled context never cuts an unfenced key sequence short.
func (t *Tmux) runCtx(ctx context.Context, args ...string) (string, error) {
	if isPaneInputCommand(args) {
		if g := paneGuardFrom(ctx); g != nil {
			return g.run(ctx, t, args)
		}
		ctx = context.Background()
	}
	return t.runCtxRaw(ctx, args...)
}

// runCtxRaw executes a tmux command as runCtx does, never through a guard.
func (t *Tmux) runCtxRaw(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, tmuxSubprocessTimeout)
	defer cancel()
	allArgs := []string{"-u"}
	allArgs = append(allArgs, t.socketArgs()...)
	allArgs = append(allArgs, args...)
	return t.exec.executeCtx(ctx, allArgs)
}

// run executes a tmux command and returns stdout. All commands include -u
// for UTF-8 regardless of locale; when SocketName is set, the server is
// addressed after -u: -L <socket> normally, or -S with the socket path
// pinned from $TMUX when the caller is a pane of that same server (see
// https://github.com/steveyegge/gastown/issues/1219). Every invocation is
// bounded by tmuxSubprocessTimeout via runCtx.
func (t *Tmux) run(args ...string) (string, error) {
	return t.runCtx(context.Background(), args...)
}

// runForAttach adds tmux's no-start-server flag for a named socket. The
// default socket keeps its existing behavior.
func (t *Tmux) runForAttach(args ...string) (string, error) {
	if t.cfg.SocketName == "" {
		return t.run(args...)
	}
	return t.run(append([]string{"-N"}, args...)...)
}

// wrapError wraps tmux errors with context.
func wrapError(err error, stderr string, args []string) error {
	stderr = strings.TrimSpace(stderr)

	// Detect specific error types
	if strings.Contains(stderr, "no current target") {
		// The server answered — it is simply holding zero sessions. Wraps
		// ErrNoServer so idempotent-teardown callers are unaffected.
		return ErrNoCurrentTarget
	}
	if strings.Contains(stderr, "no server running") ||
		strings.Contains(stderr, "error connecting to") ||
		strings.Contains(stderr, "server exited unexpectedly") {
		return ErrNoServer
	}
	if strings.Contains(stderr, "duplicate session") {
		return ErrSessionExists
	}
	if strings.Contains(stderr, "session not found") ||
		strings.Contains(stderr, "no such session") ||
		strings.Contains(stderr, "can't find session") ||
		strings.Contains(stderr, "can't find window") ||
		strings.Contains(stderr, "can't find pane") ||
		strings.Contains(stderr, "no such pane") {
		return ErrSessionNotFound
	}

	if stderr != "" {
		return fmt.Errorf("tmux %s: %s", args[0], stderr)
	}
	return fmt.Errorf("tmux %s: %w", args[0], err)
}

// probeServerAlive verifies the tmux server bound to SocketName is responsive
// before invoking new-session. This prevents the socket-clobber failure
// described in ga-h9z: when tmux is asked to create a session against a
// socket whose server is alive-but-slow, tmux's internal liveness probe can
// time out and tmux falls through to unlink+bind, spawning a parallel server
// on the same path and orphaning every session on the original.
//
// Returns:
//   - nil when SocketName is empty (default-server case is out of scope) or
//     when the server replies (alive — including the expected "session not
//     found" for the bogus probe target).
//   - nil when tmux reports "no current target" (ErrNoCurrentTarget): the
//     server answered and is alive with zero sessions, so new-session attaches
//     rather than unlinking and rebinding.
//   - nil when ErrNoServer is corroborated by a safely absent or stale socket.
//   - nil when ErrNoServer is contradicted by the socket observation but a
//     single re-probe within the same deadline gets a server answer: a
//     sibling started the server between the probe and the observation.
//   - ErrServerDegraded when the probe times out or returns any other error,
//     indicating the server is in a state where new-session would risk
//     clobbering. Callers MUST surface this and refuse to proceed.
func (t *Tmux) probeServerAlive() error {
	if t.cfg.SocketName == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), newSessionProbeTimeout)
	defer cancel()
	_, err := t.runCtx(ctx, "has-session", "-t", "="+probeSessionName)
	if err == nil {
		// Server is alive and (improbably) actually has a session with the
		// probe name. Still safe — server responded.
		return nil
	}
	if errors.Is(err, ErrSessionNotFound) {
		// Healthy server, just doesn't have the probe session. Safe.
		return nil
	}
	if errors.Is(err, ErrNoCurrentTarget) {
		// The server answered: it is alive with zero sessions, so new-session
		// attaches rather than unlinking and rebinding. Never a stale socket.
		return nil
	}
	if errors.Is(err, ErrNoServer) {
		path := t.namedServerSocketPath()
		observationErr := t.observeServerSocket(ctx, path)
		if observationErr == nil {
			return nil
		}
		// A sibling may have started a server on this socket after the first
		// probe. Re-probe once within the same deadline; only a server answer
		// proves the socket is live and responsive. An exhausted budget
		// refuses without a second request.
		reprobeErr := ctx.Err()
		if reprobeErr == nil {
			_, reprobeErr = t.runCtx(ctx, "has-session", "-t", "="+probeSessionName)
			if reprobeErr == nil || errors.Is(reprobeErr, ErrSessionNotFound) || errors.Is(reprobeErr, ErrNoCurrentTarget) {
				return nil
			}
		}
		// Do not wrap ErrNoServer here: callers such as EnsureSessionFresh
		// must not retry a guarded no-server result as an ordinary absence.
		return fmt.Errorf("%w: protocol=no-server path=%s observation=%w reprobe=%v", ErrServerDegraded, path, observationErr, reprobeErr) //nolint:errorlint // the re-probe result is diagnostic only; wrapping it would expose ErrNoServer to retrying callers
	}
	// Timeout, fork failure, or any other unrecognized error: server is in
	// an indeterminate state. Refuse to proceed rather than let tmux silently
	// fork into a parallel server.
	return fmt.Errorf("%w (socket=%s): %w", ErrServerDegraded, t.cfg.SocketName, err)
}

// NewSession creates a new detached tmux session.
func (t *Tmux) NewSession(name, workDir string) error {
	if err := validateSessionName(name); err != nil {
		return err
	}
	if err := t.probeServerAlive(); err != nil {
		return err
	}
	args := []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	pane, err := t.run(args...)
	if err != nil {
		return err
	}
	t.markAgentPane(name, pane)
	_ = t.ConfigureServer()
	// tmux 3.3+ sets window-size=manual on detached sessions, locking them
	// at 80x24 even after a client attaches. Reset to "latest" so the window
	// adapts to the largest attached client.
	t.run("set-option", "-wt", name, "window-size", "latest") //nolint:errcheck // best-effort
	return nil
}

// NewSessionWithCommand creates a new detached tmux session that immediately runs a command.
// Unlike NewSession + SendKeys, this avoids race conditions where the shell isn't ready
// or the command arrives before the shell prompt. The command runs directly as the
// initial process of the pane.
// See: https://github.com/anthropics/gastown/issues/280
func (t *Tmux) NewSessionWithCommand(name, workDir, command string) error {
	if err := validateSessionName(name); err != nil {
		return err
	}
	if err := t.probeServerAlive(); err != nil {
		return err
	}
	args := []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	// Add the command as the last argument - tmux runs it as the pane's initial process
	args = append(args, t.wrapPaneCommand(command))
	pane, err := t.run(args...)
	if err != nil {
		return err
	}
	t.markAgentPane(name, pane)
	_ = t.ConfigureServer()
	// tmux 3.3+: reset window-size from manual to latest (see NewSession).
	t.run("set-option", "-wt", name, "window-size", "latest") //nolint:errcheck // best-effort
	return nil
}

// sessionEnvUnsetKeys returns the sorted keys of env whose value is empty.
//
// An empty value is this repo's spelling of "withhold this var from the child",
// not "set it to the empty string" — see processenv.ControllerOnlyEnvKeys and
// convergence.ScrubTokenEnv. A session env map is an OVERLAY on an environment
// the child already inherits (the tmux server's global env), so a key the caller
// merely omitted arrives carrying the server's value; only an explicit
// withholding removes it.
func sessionEnvUnsetKeys(env map[string]string) []string {
	var keys []string
	for k, v := range env {
		if v == "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// withEnvUnsetPrefix prefixes command with `env -u KEY ...` so the process tmux
// execs starts without those vars. This covers the INITIAL exec only — it is a
// property of one command string, not of the session — which is why
// markSessionEnvRemoved has to carry the same withholding forward.
func withEnvUnsetPrefix(command string, unsetKeys []string) (string, error) {
	for _, key := range unsetKeys {
		if !validEnvNameRe.MatchString(key) {
			return "", fmt.Errorf("invalid environment variable name %q for tmux env -u", key)
		}
	}
	if len(unsetKeys) == 0 || command == "" {
		return command, nil
	}
	var prefix string
	for _, k := range unsetKeys {
		prefix += " -u " + k
	}
	return "env" + prefix + " " + command, nil
}

func validateUnsetEnvKeys(env map[string]string) error {
	for key, value := range env {
		if value == "" && !validEnvNameRe.MatchString(key) {
			return fmt.Errorf("invalid environment variable name %q for tmux env -u", key)
		}
	}
	return nil
}

// durableWithholdKeys returns the empty-valued keys whose withholding must
// SURVIVE into later processes, rather than only applying to the command tmux
// execs first.
//
// That is controller-scope credentials, the BEADS_ namespace, bd's ambient
// remote selectors (processenv.BeadsRemoteSelectorEnvKeys: a BD_REMOTE in the
// tmux server's global env would redirect a relaunched agent's bd), and the
// demand-spawn keys. A selected workspace can pin any current or future BEADS_
// key empty to prevent ambient state from redirecting it, and a warm respawn
// must retain that choice. Any copy of a demand-spawn key pinned empty
// (processenv.DemandSpawnEnvKeys) names some other spawn, and respawn-pane
// would hand it to the relaunched agent: a warm box an older gc provisioned
// holds its own `-e GC_TRIGGER_BEAD_ID`, and a tmux server started from an
// agent's pane holds that pane's ids in its global env. The other keys a
// session env pins empty — CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, the CODEX_
// pair — are nesting-detection flags, not authority: the `env -u` prefix
// already gives them the behavior they need on the launched command.
func durableWithholdKeys(env map[string]string) []string {
	var keys []string
	for _, k := range sessionEnvUnsetKeys(env) {
		if processenv.IsControllerOnlyEnv(k) || processenv.IsDemandSpawnEnv(k) || processenv.IsBeadsRemoteSelectorEnv(k) || strings.HasPrefix(k, "BEADS_") {
			keys = append(keys, k)
		}
	}
	return keys
}

// markSessionEnvRemoved marks keys for REMOVAL in the session environment
// (`set-environment -r`), so every process tmux starts in this session from now
// on — respawn-pane, new-window, split-window — is started without them.
//
// This is the durable half of the withholding contract, and it is what makes the
// relaunch path safe: respawn-pane takes no env argument, so a warm box that
// carried the withholding only as an `env -u` command prefix would hand the
// server's real value to the respawned agent. `-r` is not `-u`: -u unsets the
// SESSION entry and lets the server's global value show through again, which is
// the bug rather than the fix.
//
// A session that no longer exists is the one tolerated failure, and it is not a
// swallow: a short-lived pane command can exit and take its session down while
// this call is in flight, and a session that is gone has no pane to leak into
// and no warm box to respawn, so the control is vacuous rather than unapplied.
// That condition is confirmed by ASKING tmux, not by matching stderr — tmux 3.4
// answers set-environment with "no such session" and has-session with "can't
// find session", so only one of the two is classified, and wording is not a
// contract. Every other failure is a real failure to apply a security control
// and is returned.
func (t *Tmux) markSessionEnvRemoved(session string, keys []string) error {
	for _, key := range keys {
		if !validEnvNameRe.MatchString(key) {
			return fmt.Errorf("invalid environment variable name %q for tmux session removal", key)
		}
	}
	for _, k := range keys {
		if _, err := t.run("set-environment", "-t", sessionTarget(session), "-r", k); err != nil {
			if alive, probeErr := t.HasSession(session); probeErr == nil && !alive {
				return nil
			}
			return fmt.Errorf("marking %s for removal from session %q env: %w", k, session, err)
		}
	}
	return nil
}

// NewSessionWithCommandAndEnv creates a new detached tmux session with environment
// variables set via -e flags. This ensures the initial shell process inherits the
// correct environment from the session, rather than inheriting from the tmux server
// or parent process. The -e flags set session-level environment before the shell
// starts, preventing stale env vars (e.g., GT_ROLE from a parent mayor session)
// from leaking into crew/polecat shells.
//
// The command should still use 'exec env' for WaitForCommand detection compatibility,
// but -e provides defense-in-depth for the initial shell environment.
// Requires tmux >= 3.2.
//
// Empty-valued keys are WITHHELD by the `env -u` command prefix, which covers
// the command new-session execs. The keys durableWithholdKeys names
// (controller-scope credentials, the BEADS_ namespace, the demand-spawn keys)
// additionally get the durable session-environment marker, which covers every
// process started in the session afterwards — above all respawn-pane. Both are
// required for those keys and each was falsified against a real tmux 3.4:
// new-session starts the command before any follow-up can land, so the marker
// alone leaves the CREATED pane exposed; the prefix alone leaves the RESPAWNED
// pane exposed.
//
// Non-empty values that are not argv-safe (see [runtime.ArgvSafeEnvKey]) never
// reach the command line: the whole new-session command is staged through a
// private file instead — see [Tmux.runNewSession]. The session environment tmux
// ends up holding is identical either way.
func (t *Tmux) NewSessionWithCommandAndEnv(name, workDir, command string, env map[string]string) error {
	return t.newSessionWithCommandAndEnv(name, workDir, command, env, runtime.ProgramStatusArm{})
}

// newSessionWithCommandAndEnv is NewSessionWithCommandAndEnv arming the
// session's program-status capture as arm declares (see program_capture.go).
// The zero arm, and an arm the capability gate refuses, create exactly as
// NewSessionWithCommandAndEnv always has. An armed create runs one command
// list: new-session, then the pane's nonce and tap. When a later command of
// that list fails the session still exists (its pane id was printed): it is
// marked, fenced and has its credentials withheld as any other, the arm
// failure is logged, and create succeeds; heal re-arms the pane.
func (t *Tmux) newSessionWithCommandAndEnv(name, workDir, command string, env map[string]string, arm runtime.ProgramStatusArm) error {
	if err := validateSessionName(name); err != nil {
		return err
	}
	if err := validateUnsetEnvKeys(env); err != nil {
		return err
	}
	if err := t.probeServerAlive(); err != nil {
		return err
	}
	plan := t.planCapture(arm)
	args := []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", name}
	if workDir != "" {
		args = append(args, "-c", workDir)
	}
	// Add -e flags to set environment variables in the session before the shell starts.
	// Keys are sorted for deterministic behavior.
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	unsetKeys := sessionEnvUnsetKeys(env)
	for _, k := range keys {
		if env[k] != "" {
			args = append(args, "-e", fmt.Sprintf("%s=%s", k, env[k]))
		}
	}
	// For vars that need unsetting, prefix the command with env -u flags. The
	// pane's shell would otherwise inherit them from the tmux server's global
	// environment, which holds whatever the controller exported when the server
	// started. This prefix is a property of THIS command only. It sits
	// outside the relay, so the relay never holds a withheld value its
	// child could read.
	var err error
	command, err = withEnvUnsetPrefix(plan.wrapRelay(command), unsetKeys)
	if err != nil {
		return err
	}
	command = plan.execPaneRoot(command)
	// Add the command as the last argument
	args = append(args, t.wrapPaneCommand(command))
	cmds := [][]string{args}
	if plan != nil {
		cmds = append(cmds, plan.armCommands(paneTarget(name), false)...)
	}
	pane, err := t.runNewSession(cmds, env)
	t.programArms.noteArmed(plan)
	if err != nil {
		created := firstLine(outputBeforeError(err))
		if plan == nil || !wellFormedTmuxID(created, '%') {
			return err
		}
		_, _ = fmt.Fprintf(captureWarningOut, "warning: session %q: arming program-status capture: %v\n", name, err)
		pane = created
	}
	t.markAgentPane(name, pane)
	t.publishInputFence(name, pane, env)
	// Carry the durable withholding into the session environment, so it
	// survives into every later process — above all respawn-pane, which the
	// warm-box relaunch path uses and which takes no env argument at all. Fail
	// closed: a session that silently kept a withheld credential or trigger id
	// is the defect this prevents.
	if err := t.markSessionEnvRemoved(name, durableWithholdKeys(env)); err != nil {
		return err
	}
	_ = t.ConfigureServer()
	// tmux 3.3+: reset window-size from manual to latest (see NewSession).
	t.run("set-option", "-wt", name, "window-size", "latest") //nolint:errcheck // best-effort
	return nil
}

// EnsureSessionFresh ensures a session is available and healthy.
// If the session exists but is a zombie (Claude not running), it kills the session first.
// This prevents "session already exists" errors when trying to restart dead agents.
//
// A session is considered a zombie if:
// - The tmux session exists
// - But Claude (node process) is not running in it
//
// Uses create-first approach to avoid TOCTOU race conditions in multi-agent
// environments where another agent could create the same session between a
// check and create call.
//
// Returns nil if session was created successfully or already exists with a running agent.
func (t *Tmux) EnsureSessionFresh(name, workDir string) error {
	if err := validateSessionName(name); err != nil {
		return err
	}

	// Try to create the session first (atomic — avoids check-then-create race)
	err := t.NewSession(name, workDir)
	if err == nil {
		return nil // Created successfully
	}
	if !errors.Is(err, ErrSessionExists) {
		return fmt.Errorf("creating session: %w", err)
	}

	// Session already exists — check if it's a zombie
	if t.IsAgentRunning(name) {
		// Session is healthy (agent running) — nothing to do
		return nil
	}

	// Zombie session: tmux alive but agent dead
	// Kill it so we can create a fresh one
	// Use KillSessionWithProcesses to ensure all descendant processes are killed
	if err := t.KillSessionWithProcesses(name); err != nil {
		return fmt.Errorf("killing zombie session: %w", err)
	}

	// Create fresh session (handle race: another agent may have created it
	// between our kill and this create — that's fine, treat as success)
	err = t.NewSession(name, workDir)
	if errors.Is(err, ErrSessionExists) {
		return nil
	}
	return err
}

// KillSession terminates a tmux session.
func (t *Tmux) KillSession(name string) error {
	_, err := t.run("kill-session", "-t", sessionTarget(name))
	return err
}

// processKillGracePeriod is how long to wait after SIGTERM before sending SIGKILL.
// 2 seconds gives processes time to clean up gracefully. The previous 100ms was too short
// and caused Claude processes to become orphans when they couldn't shut down in time.
const processKillGracePeriod = 2 * time.Second

// processExitCheckInterval bounds how long cleanup waits after observing that a
// TERM-targeted process has exited. The full grace period is reserved for
// processes that remain alive and may still be flushing state.
const processExitCheckInterval = 25 * time.Millisecond

type processTarget struct {
	PID       int
	StartTime string
}

func (t processTarget) String() string {
	return strconv.Itoa(t.PID)
}

type processKillPlan struct {
	Descendants       []processTarget
	Leader            *processTarget
	PreserveExclusion bool
}

func terminateProcesses(targets []processTarget) error {
	return terminateProcessSet(
		targets,
		processKillGracePeriod,
		func(target processTarget, signal processSignal) (bool, error) {
			return signalProcessTargetIfCurrent(target, signal, proctable.ProcessIdentity, signalPID)
		},
		func(target processTarget) (bool, error) {
			return verifyProcessTargetIdentity(target, proctable.ProcessIdentity)
		},
		time.Sleep,
		time.Now,
	)
}

func signalProcessTargetIfCurrent(
	target processTarget,
	signal processSignal,
	startTime func(int) (string, error),
	signalPID func(int, processSignal) error,
) (bool, error) {
	if signalPID == nil {
		return false, fmt.Errorf("process signal collaborator is nil")
	}
	matches, err := verifyProcessTargetIdentity(target, startTime)
	if err != nil || !matches {
		return false, err
	}
	if err := signalPID(target.PID, signal); err != nil {
		if isProcessSignalGoneError(err) {
			return false, nil
		}
		return false, fmt.Errorf("signaling PID %d with %s: %w", target.PID, signal, err)
	}
	return true, nil
}

func verifyProcessTargetIdentity(target processTarget, startTime func(int) (string, error)) (bool, error) {
	if target.PID <= 1 || normalizeProcessStartTime(target.StartTime) == "" || startTime == nil {
		return false, nil
	}
	current, err := startTime(target.PID)
	if err != nil {
		if errors.Is(err, proctable.ErrProcessGone) {
			return false, nil
		}
		return false, fmt.Errorf("reading current identity for PID %d: %w", target.PID, err)
	}
	return normalizeProcessStartTime(current) == normalizeProcessStartTime(target.StartTime), nil
}

func normalizeProcessStartTime(startTime string) string {
	return strings.Join(strings.Fields(startTime), " ")
}

// terminateProcessSet gives each process a graceful TERM window, but returns as
// soon as every target is observed dead. KILL is reserved for the targets still
// alive when the grace period expires. Injected side effects keep the timing and
// escalation policy deterministic in unit tests.
//
// A target this process may not signal (isProcessSignalDeniedError: a
// root-owned sudo wrapper an agent runs under) is left to the session's own
// teardown, the hangup tmux's kill-session delivers to its terminal: it is
// watched for the same grace period, and only one still alive at its end is
// an error, carrying the refusal. It is never sent KILL, which would be
// refused the same way.
func terminateProcessSet(
	targets []processTarget,
	gracePeriod time.Duration,
	signalProcess func(processTarget, processSignal) (bool, error),
	isAlive func(processTarget) (bool, error),
	sleep func(time.Duration),
	now func() time.Time,
) error {
	if len(targets) == 0 {
		return nil
	}
	var result error
	remaining := make([]processTarget, 0, len(targets))
	denied := make(map[processTarget]error)
	for _, target := range targets {
		signaled, err := signalProcess(target, processSignalTerm)
		if err != nil && isProcessSignalDeniedError(err) {
			denied[target] = err
			remaining = append(remaining, target)
			continue
		}
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if signaled {
			remaining = append(remaining, target)
		}
	}

	deadline := now().Add(gracePeriod)
	var probeErr error
	remaining, probeErr = liveProcessTargets(remaining, isAlive)
	result = errors.Join(result, probeErr)
	for len(remaining) > 0 {
		left := deadline.Sub(now())
		if left <= 0 {
			break
		}
		delay := processExitCheckInterval
		if delay > left {
			delay = left
		}
		sleep(delay)
		remaining, probeErr = liveProcessTargets(remaining, isAlive)
		result = errors.Join(result, probeErr)
	}
	for _, target := range remaining {
		if deniedErr, ok := denied[target]; ok {
			result = errors.Join(result, fmt.Errorf("PID %d outlived its session's teardown and refuses signals from this process: %w", target.PID, deniedErr))
			continue
		}
		_, err := signalProcess(target, processSignalKill)
		result = errors.Join(result, err)
	}
	return result
}

func liveProcessTargets(targets []processTarget, isAlive func(processTarget) (bool, error)) ([]processTarget, error) {
	live := make([]processTarget, 0, len(targets))
	var result error
	for _, target := range targets {
		alive, err := isAlive(target)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if alive {
			live = append(live, target)
		}
	}
	return live, result
}

type paneProcessState struct {
	PID  int
	Dead bool
}

var errEmptyPaneProcessState = errors.New("empty pane process state")

// capturePaneProcessKillPlan binds a tmux pane to exactly one coherent process
// snapshot. The live pane PID and its current start identity bracket the
// snapshot, rejecting remain-on-exit stale-PID reuse and live respawn during
// discovery. Every uncertainty fails closed with an empty plan; an exclusion
// request also preserves cleanup-first ordering because the uncertain tree may
// own it. Signal delivery later rechecks identity but is not atomic with that
// portable check.
func capturePaneProcessKillPlan(
	observe func() (paneProcessState, error),
	snapshot func() ([]proctable.ProcessRecord, error),
	currentIdentity func(int) (string, error),
	exclude map[int]bool,
) (processKillPlan, error) {
	empty := processKillPlan{PreserveExclusion: len(exclude) > 0}
	if observe == nil || snapshot == nil || currentIdentity == nil {
		return empty, fmt.Errorf("pane process binding collaborator is nil")
	}

	before, err := observe()
	if err != nil {
		return empty, fmt.Errorf("observing pane before process snapshot: %w", err)
	}
	if before.Dead {
		return empty, nil
	}
	if before.PID <= 1 {
		return empty, fmt.Errorf("invalid live pane PID %d before process snapshot", before.PID)
	}
	beforeIdentity, err := currentIdentity(before.PID)
	if err != nil {
		if errors.Is(err, proctable.ErrProcessGone) {
			return empty, nil
		}
		return empty, fmt.Errorf("reading pane process identity before snapshot: %w", err)
	}
	beforeIdentity = normalizeProcessStartTime(beforeIdentity)
	if beforeIdentity == "" {
		return empty, fmt.Errorf("empty pane process identity before snapshot")
	}

	records, err := snapshot()
	if err != nil {
		return empty, fmt.Errorf("snapshotting pane processes: %w", err)
	}

	after, err := observe()
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return empty, nil
		}
		return empty, fmt.Errorf("observing pane after process snapshot: %w", err)
	}
	if after.Dead {
		return empty, nil
	}
	if after.PID != before.PID {
		return empty, fmt.Errorf("pane PID changed during process snapshot: %d to %d", before.PID, after.PID)
	}
	afterIdentity, err := currentIdentity(after.PID)
	if err != nil {
		if errors.Is(err, proctable.ErrProcessGone) {
			return empty, nil
		}
		return empty, fmt.Errorf("reading pane process identity after snapshot: %w", err)
	}
	afterIdentity = normalizeProcessStartTime(afterIdentity)
	if afterIdentity == "" {
		return empty, fmt.Errorf("empty pane process identity after snapshot")
	}
	if afterIdentity != beforeIdentity {
		return empty, fmt.Errorf("pane process identity changed during snapshot")
	}

	rootMatches := 0
	for _, record := range records {
		if record.PID != before.PID {
			continue
		}
		rootMatches++
		if normalizeProcessStartTime(record.StartTime) != beforeIdentity {
			return empty, fmt.Errorf("process snapshot root identity does not match live pane")
		}
	}
	if rootMatches != 1 {
		return empty, fmt.Errorf("process snapshot contains %d records for live pane PID %d", rootMatches, before.PID)
	}
	return buildProcessKillPlan(before.PID, records, exclude), nil
}

// buildProcessKillPlan is the deterministic, I/O-free teardown selector. It
// walks one process-table snapshot deepest-first, guards cycles, appends
// same-group orphan trees in stable order, and carries the captured start-time
// identity on every target. Missing or ambiguous root identity fails closed.
func buildProcessKillPlan(rootPID int, records []proctable.ProcessRecord, exclude map[int]bool) processKillPlan {
	if rootPID <= 1 || len(records) == 0 {
		return processKillPlan{PreserveExclusion: len(exclude) > 0}
	}

	byPID := make(map[int]proctable.ProcessRecord, len(records))
	children := make(map[int][]int, len(records))
	for _, record := range records {
		if record.PID <= 1 {
			continue
		}
		if _, duplicate := byPID[record.PID]; duplicate {
			return processKillPlan{PreserveExclusion: len(exclude) > 0}
		}
		record.StartTime = normalizeProcessStartTime(record.StartTime)
		byPID[record.PID] = record
		if record.PPID != record.PID {
			children[record.PPID] = append(children[record.PPID], record.PID)
		}
	}
	root, ok := byPID[rootPID]
	if !ok || root.StartTime == "" {
		return processKillPlan{PreserveExclusion: len(exclude) > 0}
	}
	for parent := range children {
		sort.Ints(children[parent])
	}

	visited := make(map[int]bool, len(byPID))
	postorder := func(start int, allowed func(int) bool, emit func(int)) {
		type frame struct {
			pid      int
			expanded bool
		}
		stack := []frame{{pid: start}}
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if current.expanded {
				emit(current.pid)
				continue
			}
			if visited[current.pid] || !allowed(current.pid) {
				continue
			}
			visited[current.pid] = true
			stack = append(stack, frame{pid: current.pid, expanded: true})
			childPIDs := children[current.pid]
			for index := len(childPIDs) - 1; index >= 0; index-- {
				childPID := childPIDs[index]
				if !visited[childPID] && allowed(childPID) {
					stack = append(stack, frame{pid: childPID})
				}
			}
		}
	}

	plan := processKillPlan{}
	appendTarget := func(pid int) {
		if exclude[pid] {
			plan.PreserveExclusion = true
			return
		}
		if pid == rootPID {
			return
		}
		record, exists := byPID[pid]
		if !exists || record.StartTime == "" {
			return
		}
		plan.Descendants = append(plan.Descendants, processTarget{PID: pid, StartTime: record.StartTime})
	}
	postorder(rootPID, func(pid int) bool {
		_, exists := byPID[pid]
		return exists
	}, appendTarget)

	// Only a process-group leader (PGID == PID) proves ownership of the group:
	// while that leader identity is live the kernel cannot reuse its PID as a
	// foreign group ID, and processes outside its OS session cannot join it.
	// When the pane PID merely inherited somebody else's group, group membership
	// is not ownership and we retain only the captured descendant tree. For an
	// owned group, members outside that tree are its init/subreaper-adopted tail.
	// Order each orphan tree deepest-first and resolve disconnected/cyclic
	// components by PID.
	//
	// The same proof holds for every captured descendant that leads its own
	// group: the program-status relay runs its program in a session and group
	// of its own (as any setsid'd child does), and that group's
	// reparented members are the program's, never the pane leader's. An
	// excluded descendant's group stays as preserved as its leader.
	owned := make(map[int]bool)
	for pid := range visited {
		if record := byPID[pid]; record.PGID == pid && (pid == rootPID || !exclude[pid]) {
			owned[pid] = true
		}
	}
	if len(owned) > 0 {
		extra := make(map[int]bool)
		for pid, record := range byPID {
			if !visited[pid] && owned[record.PGID] && record.PPID > 0 {
				extra[pid] = true
			}
		}
		roots := make([]int, 0, len(extra))
		all := make([]int, 0, len(extra))
		for pid := range extra {
			all = append(all, pid)
			if !extra[byPID[pid].PPID] {
				roots = append(roots, pid)
			}
		}
		sort.Ints(roots)
		sort.Ints(all)
		allowedExtra := func(pid int) bool { return extra[pid] }
		for _, pid := range roots {
			postorder(pid, allowedExtra, appendTarget)
		}
		for _, pid := range all {
			postorder(pid, allowedExtra, appendTarget)
		}
	}

	if !exclude[rootPID] {
		leader := processTarget{PID: rootPID, StartTime: root.StartTime}
		plan.Leader = &leader
	}
	return plan
}

func terminateProcessKillPlan(plan processKillPlan) error {
	err := terminateProcesses(plan.Descendants)
	if plan.Leader != nil {
		err = errors.Join(err, terminateProcesses([]processTarget{*plan.Leader}))
	}
	return err
}

func teardownSessionProcessPlan(
	plan processKillPlan,
	discoveryErr error,
	killSession func() error,
	terminatePlan func(processKillPlan) error,
	killConfirmsMissing func(error) bool,
) error {
	var terminationErr error
	if plan.PreserveExclusion {
		terminationErr = terminatePlan(plan)
	}
	killErr := killSession()
	if !plan.PreserveExclusion {
		terminationErr = terminatePlan(plan)
	}
	killConfirmedMissing := killConfirmsMissing(killErr)
	if killConfirmedMissing {
		killErr = nil
	}
	// A discovery error that only reports a missing session or server is
	// superseded by the later kill answer. When the kill itself fails, that
	// stale ErrSessionNotFound must not mask the kill error from callers that
	// treat missing sessions as idempotent success.
	if (killConfirmedMissing || killErr != nil) && (errors.Is(discoveryErr, ErrSessionNotFound) ||
		errors.Is(discoveryErr, ErrNoServer) || errors.Is(discoveryErr, errEmptyPaneProcessState)) {
		discoveryErr = nil
	}
	return errors.Join(discoveryErr, terminationErr, killErr)
}

// sessionOrServerMissing reports a kill-session error that confirms the
// session is gone: tmux could not find it, or no server is running at all.
func sessionOrServerMissing(err error) bool {
	return errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer)
}

// sessionMissingOnLiveServer accepts only a responsive server's answer: no such
// session, or no sessions at all. A missing server is an uncertain inventory
// observation and must reach the caller.
func sessionMissingOnLiveServer(err error) bool {
	return errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoCurrentTarget)
}

func processExclusionSet(pids []string) map[int]bool {
	exclude := make(map[int]bool, len(pids))
	for _, raw := range pids {
		pid, err := strconv.Atoi(strings.TrimSpace(raw))
		if err == nil && pid > 1 {
			exclude[pid] = true
		}
	}
	return exclude
}

// KillSessionWithProcesses terminates a tmux session and its owned processes.
// Selection uses one process-table snapshot and every direct signal is fenced
// by the target's captured start-time identity.
//
// Unlike KillSessionWithProcessesExcluding, it treats a missing server as
// success, on purpose: its callers are start-path rollback, zombie or
// dead-pane replacement, and orphan sweeps, each of which only needs the
// session gone, and a server that is not running holds nothing left to tear
// down. Provider.Stop, which must not read a missing server as a certified
// absence, goes through KillSessionWithProcessesExcluding instead.
func (t *Tmux) KillSessionWithProcesses(name string) error {
	plan, discoveryErr := t.capturePaneProcessKillPlan(name, nil)

	// Let tmux, the pane leader's parent, terminate and reap the live leader
	// before using direct descendant/leader signals as identity-fenced fallbacks.
	// Killing a "sleep & wait" child first lets its shell exit before tmux owns
	// teardown and can leave that shell as an unreaped zombie on Linux.
	return teardownSessionProcessPlan(plan, discoveryErr, func() error { return t.KillSession(name) }, terminateProcessKillPlan, sessionOrServerMissing)
}

// KillSessionWithProcessesExcluding is like KillSessionWithProcesses but excludes
// specified PIDs from being killed. This is essential for self-kill scenarios where
// the calling process (e.g., gt done) is running inside the session it's terminating.
// Without exclusion, the caller would be killed before completing the cleanup.
func (t *Tmux) KillSessionWithProcessesExcluding(name string, excludePIDs []string) error {
	exclude := processExclusionSet(excludePIDs)
	plan, discoveryErr := t.capturePaneProcessKillPlan(name, exclude)

	// An exclusion captured inside this pane is the self-close case: finish the
	// non-excluded cleanup first so the in-pane caller is not torn down early.
	// A foreign exclusion needs no such delay, so tmux owns and reaps the live
	// leader first, before identity-fenced direct fallbacks. A missing session
	// on a responsive server is idempotent success. A missing server is an
	// uncertain inventory observation and must reach the caller.
	return teardownSessionProcessPlan(plan, discoveryErr, func() error { return t.KillSession(name) }, terminateProcessKillPlan, sessionMissingOnLiveServer)
}

// KillSessionWithCertifiedPaneProcessesExcluding captures the process trees of
// the already-certified pane IDs, then kills the already-certified session ID
// and terminates the captured trees, ordered like
// KillSessionWithProcessesExcluding. It never accepts a session name,
// preventing a post-certification name lookup from targeting a replacement
// session, and it fails closed before any kill when a certified pane cannot be
// captured.
func (t *Tmux) KillSessionWithCertifiedPaneProcessesExcluding(sessionID string, paneIDs, excludePIDs []string) error {
	exclude := processExclusionSet(excludePIDs)
	plans := make([]processKillPlan, 0, len(paneIDs))
	preserveExclusion := false
	for _, paneID := range paneIDs {
		plan, err := t.capturePaneProcessKillPlan(paneID, exclude)
		if err != nil {
			return fmt.Errorf("capturing certified pane %q for session %q: %w", paneID, sessionID, err)
		}
		plans = append(plans, plan)
		preserveExclusion = preserveExclusion || plan.PreserveExclusion
	}
	terminatePlan := t.certifiedPaneTerminator
	if terminatePlan == nil {
		terminatePlan = terminateProcessKillPlan
	}
	terminatePlans := func(processKillPlan) error {
		var err error
		for _, plan := range plans {
			err = errors.Join(err, terminatePlan(plan))
		}
		return err
	}
	return teardownSessionProcessPlan(processKillPlan{PreserveExclusion: preserveExclusion}, nil,
		func() error { return t.KillSession(sessionID) }, terminatePlans, sessionMissingOnLiveServer)
}

// KillPaneProcesses terminates the processes owned by a tmux pane. Selection
// uses one process-table snapshot and every direct signal is fenced by the
// target's captured start-time identity.
func (t *Tmux) KillPaneProcesses(pane string) error {
	plan, err := t.capturePaneProcessKillPlan(pane, nil)
	if err != nil {
		return fmt.Errorf("capturing pane process plan: %w", err)
	}
	return terminateProcessKillPlan(plan)
}

// KillPaneProcessesExcluding is like KillPaneProcesses but excludes specified PIDs
// from being killed. This is essential for self-handoff scenarios where the calling
// process (e.g., gt handoff running inside Claude Code) needs to survive long enough
// to call RespawnPane. Without exclusion, the caller would be killed before completing.
//
// The excluded PIDs should include the calling process and any ancestors that must
// survive. After this function returns, RespawnPane's -k flag will send SIGHUP to
// clean up the remaining processes.
func (t *Tmux) KillPaneProcessesExcluding(pane string, excludePIDs []string) error {
	exclude := processExclusionSet(excludePIDs)
	plan, err := t.capturePaneProcessKillPlan(pane, exclude)
	if err != nil {
		return fmt.Errorf("capturing pane process plan: %w", err)
	}
	return terminateProcessKillPlan(plan)
}

// KillServer terminates the entire tmux server and all sessions.
func (t *Tmux) KillServer() error {
	_, err := t.run("kill-server")
	if errors.Is(err, ErrNoServer) {
		return nil // Already dead
	}
	return err
}

// ConfigureServer sets tmux server options required for Gas City lifecycle
// ownership. It is safe to call repeatedly because the wrapper may outlive the
// server bound to its socket.
func (t *Tmux) ConfigureServer() error {
	return t.SetExitEmpty(false)
}

// TeardownServer terminates the tmux server after all sessions are drained.
func (t *Tmux) TeardownServer() error {
	return t.KillServer()
}

// SetExitEmpty controls the tmux exit-empty server option.
// When on (default), the server exits when there are no sessions.
// When off, the server stays running even with no sessions.
// This is useful during shutdown to prevent the server from exiting
// when all Gas Town sessions are killed but the user has no other sessions.
func (t *Tmux) SetExitEmpty(on bool) error {
	value := "on"
	if !on {
		value = "off"
	}
	_, err := t.run("set-option", "-g", "exit-empty", value)
	if errors.Is(err, ErrNoServer) {
		return nil // No server to configure
	}
	return err
}

// IsAvailable checks if tmux is installed and can be invoked.
func (t *Tmux) IsAvailable() bool {
	cmd := exec.Command("tmux", "-V")
	return cmd.Run() == nil
}

// HasSession checks if a session exists (exact match).
// Uses "=" prefix for exact matching, preventing prefix matches
// (e.g., "gt-deacon-boot" won't match when checking for "gt-deacon").
func (t *Tmux) HasSession(name string) (bool, error) {
	_, err := t.run("has-session", "-t", "="+name)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (t *Tmux) hasSessionForAttach(name string) (bool, error) {
	_, err := t.runForAttach("has-session", "-t", "="+name)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// listSessionNames returns all session names, propagating ErrNoServer so
// callers that must distinguish an unreachable server from a genuinely empty
// session list can do so. [Tmux.ListSessions] absorbs ErrNoServer into an
// empty result for its tmux-internal callers; the reconciler-facing
// [Provider.ListRunning] uses this variant to surface a total outage as a
// [runtime.PartialListError] instead of "no sessions".
func (t *Tmux) listSessionNames() ([]string, error) {
	out, err := t.run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// runtimeInventoryFormat is the per-pane line listRuntimeInventory reads:
// session name, session id, creation time, attached client count,
// window.pane index, pane_dead, pane pid, the pane's window activity,
// whether the restart marker's option mirror is set (1, or 0 when unset) and
// runtimeInventoryEnd. The marker is read as a comparison, never its value:
// tmux prints a user option raw, so a tab or newline in it could forge
// fields or another session's line.
const runtimeInventoryFormat = runtimeInventoryPaneFormat + "\t" + runtimeInventoryEnd

// runtimeInventoryPaneFormat is a runtimeInventoryFormat line's fields before
// its terminator.
const runtimeInventoryPaneFormat = "#{session_name}\t#{session_id}\t#{session_created}\t#{session_attached}\t#{window_index}.#{pane_index}\t#{pane_dead}\t#{pane_pid}\t#{window_activity}\t#{!=:#{" + restartRequestedOption + "},}"

// programRuntimeInventoryFormat is runtimeInventoryFormat with each pane's
// capture fields (programPaneFormat) before its terminator, read while the
// program-status switch is not off.
const programRuntimeInventoryFormat = runtimeInventoryPaneFormat + "\t" + programPaneFormat + "\t" + runtimeInventoryEnd

// runtimeInventoryEnd ends every runtimeInventoryFormat line, so the
// executor's trim cannot drop an empty last field (#7871) and a line cut
// short or split by an unescaped tab is visibly malformed. A line split by an
// unescaped newline need not be: a piece of it can be well-formed (see
// parseRuntimeInventory). tmux prints the terminator verbatim. It stays a
// tab-separated field: tmux 3.4 and 3.5 print a raw \x1f in a format as the
// text \037. Of the values read here, tmux escapes only the session name
// (3.2+); the rest are numbers, ids or 0/1.
const runtimeInventoryEnd = "gc-eol"

// runtimeInventoryFields is the field count of a runtimeInventoryFormat line.
const runtimeInventoryFields = 10

// programRuntimeInventoryFields is the field count of a
// programRuntimeInventoryFormat line.
const programRuntimeInventoryFields = runtimeInventoryFields + programPaneFields

// inventoryFaults is what parseRuntimeInventory could not read.
type inventoryFaults struct {
	lines    []string // the malformed lines
	sessions []string // the sessions omitted for them, sorted
}

// listRuntimeInventory reads every pane on the server with one untargeted
// list-panes -a and folds the panes into one entry per session. A live server
// holding no sessions answers "no current target", which is an empty
// inventory, as in [tmuxFetcher.FetchState]; an unreachable server
// (ErrNoServer) is an error. A malformed line costs only its session, which
// is omitted (see parseRuntimeInventory) and reported in faults; output that
// leaves no session is an error. With program set (the program-status switch
// is not off) the read also carries each pane's capture fields, and panes
// holds each session's agent pane that could be named (see foldProgramPane).
func (t *Tmux) listRuntimeInventory(ctx context.Context, program bool) (entries map[string]runtime.InventoryEntry, panes map[string]programPane, faults inventoryFaults, err error) {
	format := runtimeInventoryFormat
	if program {
		format = programRuntimeInventoryFormat
	}
	out, err := t.runCtx(ctx, "list-panes", "-a", "-F", format)
	if err != nil {
		if errors.Is(err, ErrNoCurrentTarget) {
			return map[string]runtime.InventoryEntry{}, nil, faults, nil
		}
		return nil, nil, faults, err
	}
	entries, panes, faults, wellFormed := parseRuntimeInventory(out, program)
	if len(entries) == 0 && len(faults.lines) > 0 {
		if wellFormed == 0 {
			return nil, nil, faults, fmt.Errorf("tmux list-panes: no well-formed inventory line; first malformed line %q", faults.lines[0])
		}
		return nil, nil, faults, fmt.Errorf("tmux list-panes: every session omitted for a malformed inventory line: %q", faults.sessions)
	}
	for name, e := range entries {
		if e.ActivityKnown { // the poke discount GetLastActivity applies
			e.LastActivity = t.discountedActivity(name, e.LastActivity)
			entries[name] = e
		}
	}
	return entries, panes, faults, nil
}

// inventoryFirstPane tracks a session's lowest window.pane index while
// parseRuntimeInventory folds its panes.
type inventoryFirstPane struct {
	window, pane int
}

// parseRuntimeInventory parses each line on its own, and reports the lines
// it could not parse and how many it could. A malformed line omits its
// session (its first field, when it has one), every line of it: a session
// folded from only the panes that parsed could read all-dead when its live
// pane is the malformed one. An omitted name is unread, not gone
// ([runtime.InventoryProvider]); the rest of the inventory stands, with one
// gap. tmux before 3.2 prints a session name unescaped, so a newline in a
// name splits its line, and the piece after the newline can be a well-formed
// line under the rest of the name: it reads as a session of its own, or folds
// into a real session of that name, whose liveness and other facts can then
// read wrong.
//
// program says the lines are programRuntimeInventoryFormat's; a line whose
// capture fields do not parse is malformed like any other. panes holds each
// session's agent pane that could be named.
func parseRuntimeInventory(out string, program bool) (entries map[string]runtime.InventoryEntry, panes map[string]programPane, faults inventoryFaults, wellFormed int) {
	entries = make(map[string]runtime.InventoryEntry)
	first := make(map[string]inventoryFirstPane)
	omitted := make(map[string]bool)
	want := runtimeInventoryFields
	if program {
		want = programRuntimeInventoryFields
	}
	programRows := make(map[string][]programPane)
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		name := fields[0]
		var window, pane int
		var capture programPane
		ok := len(fields) == want && fields[want-1] == runtimeInventoryEnd && name != "" &&
			(fields[8] == "0" || fields[8] == "1")
		if ok {
			windowText, paneText, _ := strings.Cut(fields[4], ".")
			var wErr, pErr error
			window, wErr = strconv.Atoi(windowText)
			pane, pErr = strconv.Atoi(paneText)
			ok = wErr == nil && pErr == nil
		}
		if ok && program {
			capture, ok = parseProgramPane(fields[runtimeInventoryFields-1:want-1], fields[5] == "1")
		}
		if !ok {
			faults.lines = append(faults.lines, line)
			if name != "" && !omitted[name] {
				omitted[name] = true
				faults.sessions = append(faults.sessions, name)
			}
			continue
		}
		wellFormed++
		sessionID, created, attached, paneDead, panePID := fields[1], fields[2], fields[3], fields[5], fields[6]

		entry, seen := entries[name]
		if !seen {
			clients, err := strconv.Atoi(attached)
			entry.AttachedKnown = err == nil && clients >= 0
			entry.Attached = entry.AttachedKnown && clients > 0
			entry.DeadKnown, entry.AllPanesDead = true, true
			entry.RestartRequested = fields[8] == "1" // a session option: every pane line carries it
		}
		switch paneDead {
		case "0":
			entry.AllPanesDead = false
		case "1":
		default:
			entry.DeadKnown = false
		}
		if !entry.DeadKnown {
			entry.AllPanesDead = false
		}

		// The session's activity is its latest window's, dead panes
		// included, as the state cache's FetchState reads it.
		if activity, err := strconv.ParseInt(strings.TrimSpace(fields[7]), 10, 64); err == nil && activity > 0 {
			if at := time.Unix(activity, 0); !entry.ActivityKnown || at.After(entry.LastActivity) {
				entry.ActivityKnown, entry.LastActivity = true, at
			}
		}

		incarnation := ""
		if sessionID != "" && created != "" && panePID != "" {
			incarnation = sessionID + ":" + created + ":" + panePID
		}
		if f, ok := first[name]; !ok || window < f.window || (window == f.window && pane < f.pane) {
			first[name] = inventoryFirstPane{window: window, pane: pane}
			entry.Incarnation = incarnation
		}
		entries[name] = entry
		if program {
			programRows[name] = append(programRows[name], capture)
		}
	}
	for _, name := range faults.sessions {
		delete(entries, name)
	}
	sort.Strings(faults.sessions)
	if program {
		panes = make(map[string]programPane)
		for name := range entries {
			if capture, named := foldProgramPane(programRows[name]); named {
				panes[name] = capture
			}
		}
	}
	return entries, panes, faults, wellFormed
}

// ListSessions returns all session names. An unreachable tmux server is
// absorbed into an empty result (no server = no sessions) for tmux-internal
// callers (FindSessionByWorkDir, CleanupOrphanedSessions) that treat "server
// down" and "no sessions" identically. Reconciler-facing liveness listing goes
// through [Provider.ListRunning], which instead reports the outage as a
// [runtime.PartialListError].
func (t *Tmux) ListSessions() ([]string, error) {
	names, err := t.listSessionNames()
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return nil, nil // No server = no sessions
		}
		return nil, err
	}
	return names, nil
}

// SessionSet provides O(1) session existence checks by caching session names.
// Use this when you need to check multiple sessions to avoid N+1 subprocess calls.
type SessionSet struct {
	sessions map[string]struct{}
}

// NewSessionSet creates a SessionSet from a list of session names.
// This is useful for testing or when session names are known from another source.
func NewSessionSet(names []string) *SessionSet {
	set := &SessionSet{
		sessions: make(map[string]struct{}, len(names)),
	}
	for _, name := range names {
		set.sessions[name] = struct{}{}
	}
	return set
}

// GetSessionSet returns a SessionSet containing all current sessions.
// Call this once at the start of an operation, then use Has() for O(1) checks.
// This replaces multiple HasSession() calls with a single ListSessions() call.
//
// Builds the map directly from tmux output to avoid intermediate slice allocation.
func (t *Tmux) GetSessionSet() (*SessionSet, error) {
	out, err := t.run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return &SessionSet{sessions: make(map[string]struct{})}, nil
		}
		return nil, err
	}

	// Count newlines to pre-size map (avoids rehashing during insertion)
	count := strings.Count(out, "\n") + 1
	set := &SessionSet{
		sessions: make(map[string]struct{}, count),
	}

	// Parse directly without intermediate slice allocation
	for len(out) > 0 {
		idx := strings.IndexByte(out, '\n')
		var line string
		if idx >= 0 {
			line = out[:idx]
			out = out[idx+1:]
		} else {
			line = out
			out = ""
		}
		if line != "" {
			set.sessions[line] = struct{}{}
		}
	}
	return set, nil
}

// Has returns true if the session exists in the set.
// This is an O(1) lookup - no subprocess is spawned.
func (s *SessionSet) Has(name string) bool {
	if s == nil {
		return false
	}
	_, ok := s.sessions[name]
	return ok
}

// Names returns all session names in the set.
func (s *SessionSet) Names() []string {
	if s == nil || len(s.sessions) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.sessions))
	for name := range s.sessions {
		names = append(names, name)
	}
	return names
}

// SessionRoster returns attributes for every session currently known to
// tmux, keyed by session name. It satisfies [runtime.SessionRosterProvider]
// by folding the per-session Attached and LastActivity reads that
// expandAgent's hot loop otherwise performs one exec at a time into a single
// list-sessions call plus one list-windows call per session (via
// GetSessionActivity, in sorted name order for deterministic call
// sequencing) — attachment state comes for free from list-sessions, but
// last-activity is intentionally NOT read from that same exec's raw
// #{session_activity} field, which is documented-stale for detached
// sessions (see rawSessionActivity).
//
// The result is an ATTRIBUTES source, not a liveness source. list-sessions
// still reports a session whose pane has exited under remain-on-exit, so
// roster membership does not imply the session is live; callers must use
// [Provider.IsRunning], whose StateCache snapshot skips panes with
// pane_dead set. Note also that the ErrNoServer absorption below reports an
// empty roster when the socket is momentarily unreachable, deliberately
// without StateCache's last-known-good preservation — one more reason a
// caller must not read an absent name here as "stopped".
func (t *Tmux) SessionRoster() (map[string]runtime.SessionRosterEntry, error) {
	out, err := t.run("list-sessions", "-F", "#{session_name}|#{session_attached}")
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return map[string]runtime.SessionRosterEntry{}, nil
		}
		return nil, err
	}

	attached := make(map[string]bool)
	names := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, count, ok := cutLast(line, "|")
		if !ok {
			continue
		}
		clients, err := parseAttachedClients(count)
		attached[name] = err == nil && clients > 0
		names = append(names, name)
	}
	sort.Strings(names)

	roster := make(map[string]runtime.SessionRosterEntry, len(names))
	for _, name := range names {
		entry := runtime.SessionRosterEntry{Attached: attached[name]}
		if activity, err := t.GetSessionActivity(name); err == nil {
			entry.LastActivity = activity
		}
		roster[name] = entry
	}
	return roster, nil
}

// ListSessionIDs returns a map of session name to session ID.
// Session IDs are in the format "$N" where N is a number.
func (t *Tmux) ListSessionIDs() (map[string]string, error) {
	out, err := t.run("list-sessions", "-F", "#{session_name}:#{session_id}")
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return nil, nil // No server = no sessions
		}
		return nil, err
	}

	if out == "" {
		return nil, nil
	}

	result := make(map[string]string)
	skipped := 0
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		// Parse "name:$id" format
		idx := strings.Index(line, ":")
		if idx > 0 && idx < len(line)-1 {
			name := line[:idx]
			id := line[idx+1:]
			result[name] = id
		} else {
			skipped++
		}
	}
	// Note: skipped lines are silently ignored for backward compatibility
	_ = skipped
	return result, nil
}

// cancelCopyModeIfParked exits copy-mode on the target session's active pane
// before key delivery. The ga-c4w WheelUpPane binding parks an interactive
// pane in copy-mode on wheel-up; tmux then routes subsequent send-keys into
// copy-mode and the controller's keystrokes (nudges, prompts, mail, the 1/2/3
// interaction responses) are silently dropped. Probing #{pane_in_mode} and
// canceling only when parked keeps the happy path untouched (no spurious
// cancel) and is a no-op for headless agent panes, which stay mouse-off and
// are never wheel-parked. Probe and cancel errors are deliberately swallowed:
// a copy-mode guard must never abort delivery on a pane that simply is not in
// a mode.
//
// target is the pane to probe: callers pass their resolved agent pane.
func (t *Tmux) cancelCopyModeIfParked(ctx context.Context, target string) {
	inMode, err := t.runCtx(ctx, "display-message", "-t", paneTarget(target), "-p", "#{pane_in_mode}")
	if err != nil || strings.TrimSpace(inMode) != "1" {
		return
	}
	_, _ = t.runCtx(ctx, "send-keys", "-t", paneTarget(target), "-X", "cancel")
}

// SendKeys sends keystrokes to a session and presses Enter.
// Always sends Enter as a separate command for reliability.
// Uses a debounce delay between paste and Enter to ensure paste completes.
func (t *Tmux) SendKeys(session, keys string) error {
	return t.SendKeysDebounced(session, keys, t.limits().DebounceMs)
}

// SendKeysDebounced sends keystrokes with a configurable delay before Enter.
// The debounceMs parameter controls how long to wait after paste before sending Enter.
// This prevents race conditions where Enter arrives before paste is processed.
//
// The keys go to the session's agent pane (agentPaneTarget), resolved once so
// the text and its Enter land in the same pane.
func (t *Tmux) SendKeysDebounced(session, keys string, debounceMs int) error {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return err
	}
	return t.sendKeysDebouncedTo(session, target, keys, debounceMs)
}

// sendKeysDebouncedTo is SendKeysDebounced into session's already-resolved
// agent pane target.
func (t *Tmux) sendKeysDebouncedTo(session, target, keys string, debounceMs int) error {
	// A human may have scrolled this pane into copy-mode (the ga-c4w wheel
	// binding); exit it first so the keystrokes reach the program instead of
	// being swallowed by copy-mode.
	t.cancelCopyModeIfParked(context.Background(), target)
	// Record this poke (and the genuine activity just before it) so that
	// GetSessionActivity can later discount our own keystroke echo for an
	// agent that never actually responds. See discountPokeActivity.
	t.recordPoke(session)
	// Send text using literal mode (-l) to handle special chars
	if _, err := t.run(append([]string{"send-keys", "-t", target, "-l"}, runtime.TmuxLiteralArgs(keys)...)...); err != nil {
		return err
	}
	// Wait for paste to be processed
	if debounceMs > 0 {
		time.Sleep(time.Duration(debounceMs) * time.Millisecond)
	}
	// Send Enter separately - more reliable than appending to send-keys
	_, err := t.run("send-keys", "-t", target, "Enter")
	return err
}

// SendKeysRaw sends keystrokes without adding Enter, to the session's agent
// pane (agentPaneTarget); an already-resolved target is used as is.
func (t *Tmux) SendKeysRaw(session, keys string) error {
	return t.sendKeysRawCtx(context.Background(), session, keys)
}

// sendKeysRawCtx is SendKeysRaw under ctx (and a fenced operation's guard).
func (t *Tmux) sendKeysRawCtx(ctx context.Context, session, keys string) error {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return err
	}
	_, err = t.runCtx(ctx, "send-keys", "-t", target, keys)
	return err
}

// SendKeysReplace sends keystrokes, clearing any pending input first.
// This is useful for "replaceable" notifications where only the latest matters.
// Uses Ctrl-U to clear the input line before sending the new message.
// The delay parameter controls how long to wait after clearing before sending (ms).
//
// The clear and the message go to the same agent pane, resolved once.
func (t *Tmux) SendKeysReplace(session, keys string, clearDelayMs int) error {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return err
	}
	// Send Ctrl-U to clear any pending input on the line
	if _, err := t.run("send-keys", "-t", target, "C-u"); err != nil {
		return err
	}

	// Small delay to let the clear take effect
	if clearDelayMs > 0 {
		time.Sleep(time.Duration(clearDelayMs) * time.Millisecond)
	}

	// Now send the actual message. The poke is keyed by session; the keys
	// go to the resolved pane.
	return t.sendKeysDebouncedTo(session, target, keys, t.limits().DebounceMs)
}

// SendKeysDelayed sends keystrokes after a delay (in milliseconds).
// Useful for waiting for a process to be ready before sending input.
func (t *Tmux) SendKeysDelayed(session, keys string, delayMs int) error {
	time.Sleep(time.Duration(delayMs) * time.Millisecond)
	return t.SendKeys(session, keys)
}

// SendKeysDelayedDebounced sends keystrokes after a pre-delay, with a custom debounce before Enter.
// Use this when sending input to a process that needs time to initialize AND the message
// needs extra time between paste and Enter (e.g., Claude prompt injection).
// preDelayMs: time to wait before sending text (for process readiness)
// debounceMs: time to wait between text paste and Enter key (for paste completion)
func (t *Tmux) SendKeysDelayedDebounced(session, keys string, preDelayMs, debounceMs int) error {
	if preDelayMs > 0 {
		time.Sleep(time.Duration(preDelayMs) * time.Millisecond)
	}
	return t.SendKeysDebounced(session, keys, debounceMs)
}

// getSessionNudgeSem returns the channel semaphore for serializing nudges to a session.
// Creates a new semaphore if one doesn't exist for this session.
// The semaphore is a buffered channel of size 1 — send to acquire, receive to release.
func getSessionNudgeSem(session string) chan struct{} {
	sem := make(chan struct{}, 1)
	actual, _ := sessionNudgeLocks.LoadOrStore(session, sem)
	return actual.(chan struct{})
}

// acquireNudgeLock attempts to acquire the per-session nudge lock with a timeout.
// Returns true if the lock was acquired, false if the timeout expired.
func acquireNudgeLock(session string, timeout time.Duration) bool {
	sem := getSessionNudgeSem(session)
	select {
	case sem <- struct{}{}:
		return true
	case <-time.After(timeout):
		return false
	}
}

// releaseNudgeLock releases the per-session nudge lock.
func releaseNudgeLock(session string) {
	sem := getSessionNudgeSem(session)
	select {
	case <-sem:
	default:
		// Lock wasn't held — shouldn't happen, but don't block
	}
}

// IsSessionAttached returns true if the session has any clients attached.
// A probe that cannot answer reads false; callers that must tell "no client"
// from "could not tell" use [Tmux.SessionAttachedWithError].
func (t *Tmux) IsSessionAttached(target string) bool {
	attached, err := t.SessionAttachedWithError(target)
	return attached && err == nil
}

// SessionAttachedWithError reports whether one or more clients are attached
// to the session. The error wraps [runtime.ErrSessionNotFound] when the
// session does not exist and [runtime.ErrRuntimeUnavailable] when the probe
// could not answer.
//
// The probe echoes #{session_name}: tmux answers a missing exact target with
// rc 0 and an empty expansion, so an empty echo is the only not-found signal,
// and an echo naming another session is a probe that answered for the wrong
// target. The echo is compared only for a bare session name; a pane id or a
// qualified target names no single session to compare against.
//
// A blank target is not-found without a probe: display-message with an empty
// -t answers for the current or most recent session, not the one asked about.
func (t *Tmux) SessionAttachedWithError(target string) (bool, error) {
	return t.sessionAttachedWithError(target, t.run)
}

func (t *Tmux) sessionAttachedWithError(target string, run func(...string) (string, error)) (bool, error) {
	if strings.TrimSpace(target) == "" {
		return false, fmt.Errorf("probing attachment of session %q: %w", target, runtime.ErrSessionNotFound)
	}
	out, err := run("display-message", "-t", paneTarget(target), "-p", "#{session_name}|#{session_attached}")
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			return false, fmt.Errorf("probing attachment of session %q: %w: %w", target, runtime.ErrSessionNotFound, err)
		}
		if errors.Is(err, ErrNoServer) {
			// Keep tmux's "no tmux server running" out of the message:
			// runtime.IsSessionGone matches that text and would read an
			// unreachable server as a gone session.
			return false, &quietCauseError{
				msg:  fmt.Sprintf("probing attachment of session %q: tmux server unreachable or empty: %v", target, runtime.ErrRuntimeUnavailable),
				errs: []error{runtime.ErrRuntimeUnavailable, err},
			}
		}
		return false, fmt.Errorf("probing attachment of session %q: %w: %w", target, runtime.ErrRuntimeUnavailable, err)
	}
	echoed, count, _ := cutLast(strings.TrimSpace(out), "|")
	if echoed == "" {
		return false, fmt.Errorf("probing attachment of session %q: %w", target, runtime.ErrSessionNotFound)
	}
	if validSessionNameRe.MatchString(target) && echoed != target {
		return false, fmt.Errorf("probing attachment of session %q: probe answered for session %q: %w", target, echoed, runtime.ErrRuntimeUnavailable)
	}
	clients, err := parseAttachedClients(count)
	if err != nil {
		return false, fmt.Errorf("probing attachment of session %q: %w: %w", target, runtime.ErrRuntimeUnavailable, err)
	}
	return clients > 0, nil
}

// quietCauseError wraps errs for errors.Is while rendering only msg.
type quietCauseError struct {
	msg  string
	errs []error
}

func (e *quietCauseError) Error() string   { return e.msg }
func (e *quietCauseError) Unwrap() []error { return e.errs }

// cutLast is [strings.Cut] around the last sep: a session name may contain
// sep, the count after it never does.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// parseAttachedClients parses #{session_attached}, which tmux reports as the
// number of attached clients, not a 0/1 flag: two clients read "2".
func parseAttachedClients(field string) (uint64, error) {
	clients, err := strconv.ParseUint(strings.TrimSpace(field), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing attached client count %q: %w", field, err)
	}
	return clients, nil
}

func (t *Tmux) isSessionAttachedForAttach(target string) bool {
	attached, err := t.sessionAttachedWithError(target, t.runForAttach)
	return attached && err == nil
}

// WakePane tries to trigger a SIGWINCH in target's agent pane with a resize
// dance, to wake up Claude Code's event loop by simulating a terminal resize.
//
// When Claude runs in a detached tmux session, its TUI library may not process
// stdin until a terminal event occurs. Attaching triggers SIGWINCH which wakes
// the event loop. The dance shrinks the agent pane by one row and restores it:
// tmux reads -y as an absolute height, so it reads the pane's height first.
// In a split window both panes resize and get back their heights. A pane
// that fills its window cannot change height, so a single-pane window gets no
// SIGWINCH (ga-vkm6pu).
//
// The pane is the session's agent pane (see agentPaneTarget), fenced to the
// session and window it was found in: a bare session target is prefix-matched
// (worker-1 gone resolves worker-10) and names the window's active pane,
// which may be a human's split. A pane it cannot name is not resized. A pane
// id or other explicit target is resized as given.
//
// Note: This always attempts the resize. Use WakePaneIfDetached to skip
// attached sessions where the wake is unnecessary.
func (t *Tmux) WakePane(target string) {
	out, err := t.readAgentPane(t.run, target, "#{window_id}.#{pane_id} #{pane_height}")
	if err != nil {
		return
	}
	pane, heightField, _ := strings.Cut(strings.TrimSpace(out), " ")
	height, err := strconv.Atoi(heightField)
	if err != nil || height < 2 {
		return
	}
	if validSessionNameRe.MatchString(target) {
		if !strings.HasPrefix(pane, "@") || !strings.Contains(pane, ".%") {
			return
		}
		target = paneTarget(target) + pane
	}
	// Both errors are discarded because the wake is best-effort.
	_, _ = t.run("resize-pane", "-t", target, "-y", strconv.Itoa(height-1))
	time.Sleep(50 * time.Millisecond)
	_, _ = t.run("resize-pane", "-t", target, "-y", strconv.Itoa(height))
}

// WakePaneIfDetached runs WakePane on pane only if session is detached, so
// it carries WakePane's limit (ga-vkm6pu). This avoids unnecessary latency on
// attached sessions where Claude is already processing terminal events. pane
// is the agent pane the caller already resolved (agentInputTarget), so the
// wake does not look it up again; a session name is resolved by WakePane.
func (t *Tmux) WakePaneIfDetached(session, pane string) {
	if t.IsSessionAttached(session) {
		return
	}
	t.WakePane(pane)
}

func (t *Tmux) providerEnv(target string) string {
	provider, err := t.GetEnvironment(target, "GC_PROVIDER")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(provider)
}

func (t *Tmux) requiresHiddenAttachedInterrupt(target string) bool {
	switch t.providerEnv(target) {
	case "gemini":
		return true
	case "":
		return t.targetLooksLikeProvider(target, "gemini")
	default:
		return false
	}
}

func (t *Tmux) ensureHiddenAttachedClient(target string) error {
	witness, err := t.captureAttachSocketWitness()
	if err != nil {
		return err
	}
	if t.isSessionAttachedForAttach(target) {
		return nil
	}

	t.hiddenAttachMu.Lock()
	if client := t.hiddenAttachClients[target]; client != nil {
		t.hiddenAttachMu.Unlock()
		return t.waitForHiddenAttachReady(target, client)
	}

	ctx, cancel := context.WithTimeout(context.Background(), hiddenAttachMaxLifetime)
	cmdArgs := t.hiddenAttachCommandArgsForWitness(target, witness)
	cmd := exec.CommandContext(ctx, "script", hiddenAttachScriptArgs(goruntime.GOOS, cmdArgs)...)
	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.hiddenAttachMu.Unlock()
		return err
	}
	if err := t.verifyAttachSocketWitness(witness); err != nil {
		_ = stdin.Close()
		cancel()
		t.hiddenAttachMu.Unlock()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		cancel()
		t.hiddenAttachMu.Unlock()
		return err
	}
	// Arm a per-attach wait-for channel so waitForHiddenAttachReady wakes on a
	// server-pushed client-attached event instead of polling display-message in
	// a loop, whose per-tick subprocesses otherwise contend with the attach
	// itself under CI CPU starvation. set-hook here happens-before that wait's
	// fast-path IsSessionAttached check, so an attach that races ahead of the
	// hook is still caught; an empty channel (set-hook failed) falls back to the
	// legacy poll.
	channel := fmt.Sprintf("gc-hidden-attach-%d", t.hiddenAttachSeq.Add(1))
	if _, err := t.run("set-hook", "-t", target, "client-attached", "wait-for -S "+channel); err != nil {
		channel = ""
	}
	client := &hiddenAttachClient{
		cancel:  cancel,
		done:    make(chan error, 1),
		stdin:   stdin,
		channel: channel,
	}
	if t.hiddenAttachClients == nil {
		t.hiddenAttachClients = make(map[string]*hiddenAttachClient)
	}
	t.hiddenAttachClients[target] = client
	t.hiddenAttachMu.Unlock()

	go func() {
		err := cmd.Wait()
		_ = stdin.Close()
		client.done <- err
		close(client.done)
		t.clearHiddenAttachClient(target, client)
	}()

	if err := t.waitForHiddenAttachReady(target, client); err != nil {
		t.CloseHiddenAttachClient(target)
		return err
	}
	return nil
}

func (t *Tmux) hiddenAttachCommandArgsForWitness(target string, witness namedSocketWitness) []string {
	args := []string{"-u"}
	if witness.canonicalPath != "" {
		args = append(args, "-N", "-S", witness.canonicalPath)
	} else if t.cfg.SocketName != "" {
		args = append(args, "-N")
		args = append(args, t.socketArgs()...)
	}
	return append(args, "attach-session", "-t", target)
}

func hiddenAttachScriptArgs(goos string, tmuxArgs []string) []string {
	if goos == "darwin" {
		args := []string{"-q", "/dev/null", "tmux"}
		return append(args, tmuxArgs...)
	}
	return []string{"-qfc", "tmux " + shellquote.Join(tmuxArgs), "/dev/null"}
}

func (t *Tmux) hiddenAttachClient(target string) *hiddenAttachClient {
	t.hiddenAttachMu.Lock()
	defer t.hiddenAttachMu.Unlock()
	return t.hiddenAttachClients[target]
}

func (t *Tmux) waitForHiddenAttachReady(target string, client *hiddenAttachClient) error {
	// Fast path: already attached. Covers a re-resolved live client and an
	// attach that completed before the hook was armed.
	if t.IsSessionAttached(target) {
		return nil
	}
	if client.channel == "" {
		return t.pollForHiddenAttachReady(target, client)
	}

	// Block on the client-attached hook's wait-for signal: the tmux server wakes
	// us the instant a client attaches, with no per-tick polling subprocess to
	// contend with the attach. tmux remembers a signal that precedes the wait, so
	// there is no signal-before-wait race. The wait-for is bounded by
	// hiddenAttachReadyTimeout (not extended — it is the same ceiling the poll
	// used), and IsSessionAttached is the authoritative confirmation on timeout.
	waitErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hiddenAttachReadyTimeout)
		defer cancel()
		_, err := t.runCtx(ctx, "wait-for", client.channel)
		waitErr <- err
	}()

	select {
	case err := <-waitErr:
		if err == nil || t.IsSessionAttached(target) {
			return nil
		}
		return fmt.Errorf("timed out waiting for hidden tmux client to attach: %w", err)
	case err, ok := <-client.done:
		if t.IsSessionAttached(target) {
			return nil
		}
		if ok && err != nil {
			return fmt.Errorf("hidden tmux client exited before attaching: %w", err)
		}
		return fmt.Errorf("hidden tmux client exited before attaching")
	}
}

// pollForHiddenAttachReady is the fallback used when the client-attached hook
// could not be armed: poll IsSessionAttached until the client attaches, the
// client exits, or the deadline elapses.
func (t *Tmux) pollForHiddenAttachReady(target string, client *hiddenAttachClient) error {
	deadline := time.Now().Add(hiddenAttachReadyTimeout)
	for time.Now().Before(deadline) {
		if t.IsSessionAttached(target) {
			return nil
		}
		select {
		case err, ok := <-client.done:
			if ok && err != nil {
				return fmt.Errorf("hidden tmux client exited before attaching: %w", err)
			}
			return fmt.Errorf("hidden tmux client exited before attaching")
		default:
		}
		time.Sleep(hiddenAttachPollInterval)
	}
	return fmt.Errorf("timed out waiting for hidden tmux client to attach")
}

func (t *Tmux) clearHiddenAttachClient(target string, client *hiddenAttachClient) {
	t.hiddenAttachMu.Lock()
	defer t.hiddenAttachMu.Unlock()
	if existing := t.hiddenAttachClients[target]; existing == client {
		delete(t.hiddenAttachClients, target)
	}
}

// CloseHiddenAttachClient tears down the short-lived hidden client used to
// make detached Gemini Ctrl-C interrupts behave like a real attached terminal.
func (t *Tmux) CloseHiddenAttachClient(target string) {
	t.hiddenAttachMu.Lock()
	client := t.hiddenAttachClients[target]
	delete(t.hiddenAttachClients, target)
	t.hiddenAttachMu.Unlock()

	if client == nil {
		return
	}
	if client.channel != "" {
		// Remove the client-attached hook armed for this client. Best-effort: a
		// killed session drops its hooks with it.
		_, _ = t.run("set-hook", "-u", "-t", target, "client-attached")
	}
	client.cancel()
	_ = client.stdin.Close()
	select {
	case <-client.done:
	case <-time.After(500 * time.Millisecond):
	}
}

func (c *hiddenAttachClient) write(input []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err := c.stdin.Write(input)
	return err
}

func hiddenAttachedKeyBytes(key string) ([]byte, bool) {
	switch strings.TrimSpace(key) {
	case "C-c":
		return []byte{0x03}, true
	case "C-u":
		return []byte{0x15}, true
	case "Enter":
		return []byte{'\r'}, true
	case "Escape":
		return []byte{0x1b}, true
	case "Up":
		return []byte{0x1b, '[', 'A'}, true
	case "Down":
		return []byte{0x1b, '[', 'B'}, true
	case "Right":
		return []byte{0x1b, '[', 'C'}, true
	case "Left":
		return []byte{0x1b, '[', 'D'}, true
	default:
		return nil, false
	}
}

// sendHiddenAttachedKeys types keys through target's hidden attach client and
// reports whether target has one.
//
// Known limit, left as is: these bytes go to an attached PTY client, and tmux
// delivers a client's input to that client's active pane, not to the marked
// agent pane (agentPaneTarget). A hidden client attaches to a session gc
// created with a single pane, so the two agree unless a human splits or adds
// windows in a Gemini session; send-keys paths are resolved instead.
//
// Inside a fenced operation each write is preceded by a check that the
// session's active pane, which receives the bytes, is the verified agent pane
// holding the fence (paneGuard.checkLive), so a human's focused split gets
// nothing. A PTY write cannot be made conditional inside tmux, so this path
// is checked rather than atomic.
func (t *Tmux) sendHiddenAttachedKeys(ctx context.Context, target string, keys ...string) (bool, error) {
	client := t.hiddenAttachClient(target)
	if client == nil {
		return false, nil
	}
	if len(keys) == 0 {
		return true, nil
	}
	// Resolve every key to its byte sequence before writing anything: an unknown
	// key must fall through to the SendKeysRaw path (used=false) without a partial
	// hidden-client write or a recorded poke.
	seqs := make([][]byte, len(keys))
	for i, key := range keys {
		seq, ok := hiddenAttachedKeyBytes(key)
		if !ok {
			return false, nil
		}
		seqs[i] = seq
	}
	// A hidden attach client injects gc's own keystrokes just like NudgeSession,
	// so record a poke here too — mirroring sendHiddenAttachedText. Without it, the
	// detached-Gemini rewind picker keys ResetInterruptedTurn drives through
	// SendKeys (and the detached Interrupt's Ctrl-C) would let gc's own final
	// keystroke echo count as the agent responding once the sequence outlasts
	// pokeEcho (see discountPokeActivity). beginPoke captures the genuine prior
	// before the first write — carrying a still-unanswered earlier poke's baseline
	// forward so chained gc echoes don't become the new prior — and stamps it only
	// after the last key lands. A failed write records nothing.
	commitPoke := t.beginPoke(target)
	for _, seq := range seqs {
		if err := t.writeHiddenAttached(ctx, client, seq, false); err != nil {
			return true, err
		}
	}
	commitPoke()
	return true, nil
}

// writeHiddenAttached writes input (text, or else keys) through a hidden
// attach client, after a fenced operation's check of the agent pane's fence.
func (t *Tmux) writeHiddenAttached(ctx context.Context, client *hiddenAttachClient, input []byte, text bool) error {
	g := paneGuardFrom(ctx)
	if g != nil {
		if err := g.checkLive(ctx, t); err != nil {
			return err
		}
	}
	if err := client.write(input); err != nil {
		return err
	}
	if g != nil {
		g.markApplied(text)
	}
	return nil
}

// sendHiddenAttachedText types text, then Enter, through target's hidden
// attach client, and reports whether target has one. Like NudgeSession (#2892)
// it never types into a pending permission prompt or an open question dialog:
// it looks at the pane before the text and again before Enter, and returns an
// error wrapping runtime.ErrPendingInteraction (or errPromptLookFailed when the
// pane cannot be read) with nothing further written. Like
// sendHiddenAttachedKeys it reaches the client's active pane, not necessarily
// the marked agent pane; inside a fenced operation each write first checks
// that the active pane is the verified agent pane (paneGuard.checkLive).
func (t *Tmux) sendHiddenAttachedText(ctx context.Context, target, text string) (bool, error) {
	client := t.hiddenAttachClient(target)
	if client == nil {
		return false, nil
	}
	if text == "" {
		return true, nil
	}
	look := t.pendingPromptRecheck(target)
	if err := look(target); err != nil {
		return true, err
	}
	// A hidden attach client injects gc's own keystrokes just like NudgeSession,
	// so record a poke here too (the residual NudgeNow gap): capture the
	// pre-nudge activity before the first write and stamp it only after the
	// trailing Enter is delivered, so a later GetSessionActivity discounts gc's
	// echo instead of counting this nudge as the agent responding (see
	// discountPokeActivity). A failed write records nothing.
	commitPoke := t.beginPoke(target)
	if err := t.writeHiddenAttached(ctx, client, []byte(text), true); err != nil {
		return true, err
	}
	if ms := t.limits().DebounceMs; ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	if err := look(target); err != nil {
		return true, err
	}
	if err := t.writeHiddenAttached(ctx, client, []byte{'\r'}, false); err != nil {
		return true, err
	}
	commitPoke()
	return true, nil
}

// isTransientSendKeysError returns true if the error from tmux send-keys is
// transient and safe to retry. "not in a mode" occurs when the target pane's
// TUI hasn't initialized its input handling yet (common during cold startup).
func isTransientSendKeysError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "not in a mode")
}

func isCommandTooLongError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "command too long")
}

func nextPasteBufferName() string {
	seq := atomic.AddUint64(&pasteBufferSeq, 1)
	return fmt.Sprintf("gc-nudge-%d-%d", os.Getpid(), seq)
}

func (t *Tmux) sendLiteralText(ctx context.Context, target, text string) error {
	if len(text) > maxSendKeysLiteralLen || t.pastesMultilineText(target, text) {
		return t.pasteLiteralText(ctx, target, text)
	}
	_, err := t.runCtx(ctx, append([]string{"send-keys", "-t", paneTarget(target), "-l"}, runtime.TmuxLiteralArgs(text)...)...)
	if isCommandTooLongError(err) {
		return t.pasteLiteralText(ctx, target, text)
	}
	return err
}

// pastesMultilineText reports whether text must reach target as one bracketed
// paste even under maxSendKeysLiteralLen. Codex (codex-cli 0.162.1) reads
// typed multi-line text as a paste burst and takes the submit Enter that
// follows as one more newline, so the message stays drafted in its composer:
// every Mayor startup prompt did. A bracketed paste arrives as one paste, and
// the Enter after it submits.
func (t *Tmux) pastesMultilineText(target, text string) bool {
	return strings.Contains(text, "\n") && sessionlog.ProviderFamily(t.providerEnv(target)) == "codex"
}

func (t *Tmux) pasteLiteralText(ctx context.Context, target, text string) error {
	tmp, err := os.CreateTemp("", "gc-tmux-paste-*")
	if err != nil {
		return fmt.Errorf("creating tmux paste buffer file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing tmux paste buffer file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing tmux paste buffer file: %w", err)
	}

	bufferName := nextPasteBufferName()
	loaded := false
	if _, err := t.runCtx(ctx, "load-buffer", "-b", bufferName, tmpName); err != nil {
		return fmt.Errorf("loading tmux paste buffer: %w", err)
	}
	loaded = true
	defer func() {
		if loaded {
			_, _ = t.run("delete-buffer", "-b", bufferName)
		}
	}()

	// Force bracketed paste so multiline nudges arrive as one paste operation
	// instead of being interpreted as individual keypresses by provider TUIs.
	if _, err := t.runCtx(ctx, "paste-buffer", "-p", "-d", "-b", bufferName, "-t", paneTarget(target)); err != nil {
		return fmt.Errorf("pasting tmux buffer: %w", err)
	}
	loaded = false
	return nil
}

func splitPasteText(text string, maxBytes int) []string {
	if maxBytes <= 0 || len(text) <= maxBytes {
		return []string{text}
	}

	chunks := make([]string, 0, (len(text)+maxBytes-1)/maxBytes)
	for len(text) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		// Invalid UTF-8 can consist entirely of continuation bytes. Preserve
		// those bytes exactly and still make progress; valid prompts never use
		// this fallback.
		if cut == 0 {
			cut = maxBytes
		}
		if newline := strings.LastIndexByte(text[:cut], '\n'); newline >= 0 {
			cut = newline + 1
		}
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	if text != "" {
		chunks = append(chunks, text)
	}
	return chunks
}

func sendPasteChunks(chunks []string, send func(string) error, pause func()) error {
	for i, chunk := range chunks {
		if err := send(chunk); err != nil {
			if i > 0 {
				return fmt.Errorf("%w after %d chunks: %w", errPartialPasteDelivery, i, err)
			}
			return err
		}
		if i+1 < len(chunks) {
			pause()
		}
	}
	return nil
}

// sendKeysLiteralWithRetry sends literal text to a tmux target, retrying on
// transient errors (e.g., "not in a mode" during agent TUI startup).
// This is the core retry loop used by both NudgeSession and NudgePane.
//
// Returns nil on success, or the last error after all retries are exhausted.
// Non-transient errors (session not found, no server) fail immediately.
//
// Related upstream issues:
//   - #1216: Nudge delivery reliability (input collision — NOT addressed here)
//   - #1275: Graceful nudge delivery (work interruption — NOT addressed here)
//
// This function ONLY addresses the startup race where the agent TUI hasn't
// initialized yet, causing tmux send-keys to fail with "not in a mode".
func (t *Tmux) sendKeysLiteralWithRetry(ctx context.Context, target, text string, timeout time.Duration) error {
	return t.sendTextWithRetry(ctx, target, text, timeout, t.sendLiteralText)
}

func (t *Tmux) sendStartupKeysLiteralWithRetry(ctx context.Context, target, text, provider string, timeout time.Duration) error {
	if len(text) > copilotMaxPasteBytes && sessionlog.ProviderFamily(provider) == "copilot" {
		chunks := splitPasteText(text, copilotMaxPasteBytes)
		// Budget the inter-chunk pauses on top of the retry window rather than
		// out of it. Spending them from `timeout` would shrink each chunk's
		// share of the configured readiness budget as the prompt grows, making
		// large prompts more timeout-prone -- the exact case chunking targets.
		// The deadline is shared across every chunk rather than per-chunk, so a
		// retry-heavy first chunk can starve the later ones and turn what would
		// have been a plain timeout into errPartialPasteDelivery.
		deadline := time.Now().Add(timeout + time.Duration(len(chunks)-1)*copilotPasteChunkDelay)
		return sendPasteChunks(chunks, func(chunk string) error {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return fmt.Errorf("agent not ready for input after %s", timeout)
			}
			return t.sendTextWithRetry(ctx, target, chunk, remaining, t.pasteLiteralText)
		}, func() {
			remaining := time.Until(deadline)
			if remaining > copilotPasteChunkDelay {
				remaining = copilotPasteChunkDelay
			}
			if remaining > 0 {
				time.Sleep(remaining)
			}
		})
	}
	return t.sendTextWithRetry(ctx, target, text, timeout, t.sendLiteralText)
}

func (t *Tmux) sendTextWithRetry(ctx context.Context, target, text string, timeout time.Duration, send func(context.Context, string, string) error) error {
	deadline := time.Now().Add(timeout)
	interval := t.nudgeLimits(ctx).NudgeRetryInterval
	var lastErr error

	for time.Now().Before(deadline) {
		err := send(ctx, target, text)
		if err == nil {
			return nil
		}
		if !isTransientSendKeysError(err) {
			return err // non-transient (session gone, no server) — fail fast
		}
		lastErr = err
		// Clamp sleep to remaining time so we don't overshoot the deadline.
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		sleep := interval
		if sleep > remaining {
			sleep = remaining
		}
		time.Sleep(sleep)
		// Grow interval by 1.5x, capped at 2s to stay responsive.
		// 500ms → 750ms → 1125ms → 1687ms → 2s (capped)
		interval = interval * 3 / 2
		if interval > 2*time.Second {
			interval = 2 * time.Second
		}
	}
	return fmt.Errorf("agent not ready for input after %s: %w", timeout, lastErr)
}

// Verified-submit tuning. After the message is pasted, the submit Enter can be
// dropped when it races an unfinished bracketed paste or a detached-pane wake,
// leaving the text drafted but never submitted (ga-bwm). For providers with a
// reliable "busy" indicator we confirm the submit landed and re-send Enter only
// while the pane is still idle — an already-submitted turn (busy) is never
// re-entered, so this cannot double-submit.
const (
	submitEnterMaxSends       = 3
	submitConfirmPollsPerSend = 4
	submitConfirmPollInterval = 150 * time.Millisecond
	submitReEnterBackoff      = 200 * time.Millisecond
)

// submitEnterAndConfirm sends the provider's submit key sequence (see
// nudgeSubmitKeySequences — a single Enter for every family this fork has
// verified so far) and confirms the message submitted by observing the pane
// go from idle to busy (see busyTransition). A pane already busy before the
// call (a stray earlier turn) confirms nothing until it has read idle. The
// sequence is never re-sent to a pane that reads busy, so a running turn,
// this submit's or an earlier one, does not receive a second submit.
//
// Returns (confirmed, sawIdle, err):
//   - confirmed: the pane read idle, then busy, so the message submitted.
//   - sawIdle: some reading showed the pane idle. False means every reading
//     was busy or failed: a turn that started before this call outlasted the
//     window, and its busy proves nothing about this submit.
//   - err: the last submit attempted failed at the tmux layer, or a look
//     refused a submit (isLookRefusal), which ends the call with no further
//     sends. A failed re-send after an earlier send succeeded wraps
//     ErrNudgeSubmitUnconfirmed: the earlier send may have submitted. A nil
//     error with confirmed false means the submit reached tmux but no
//     idle->busy transition was observed within the budget; the caller
//     judges delivery from the pane itself (see nudgeSession).
//
// sendSubmit receives the number of submits that already reached the pane: 0
// for the first, which sends the family's full key sequence, and more for a
// retry, which sends the commit key alone (nudgeSubmitRetryKeySequence).
//
// All side effects are injected so the decision logic is unit-testable without
// a live tmux server.
func submitEnterAndConfirm(sendSubmit func(attempt int) error, wake func(), busy func() (bool, error), sleep func(time.Duration)) (bool, bool, error) {
	confirmed, sawIdle, _, err := submitAndConfirm(sendSubmit, wake, busy, nil, sleep)
	return confirmed, sawIdle, err
}

// submitAndConfirm is submitEnterAndConfirm for a submit sequence of either
// kind, also reporting how many submits it sent. mayResend is nil for a
// sequence that cannot interrupt a turn (plain Enter). For one that can
// (Codex's Escape-led submit, see submitSequenceInterrupts) it is set, and the
// loop then sends only into a pane it has evidence is waiting for the submit:
//
//   - the first submit is held while the baseline reading is busy (a turn
//     running since before the call), and is sent at a later round once the
//     pane reads idle and mayResend agrees;
//   - every later submit needs mayResend to report, from a look taken right
//     before the send, that the message still sits unsubmitted in an idle
//     composer. A drained composer means the earlier submit was taken: its
//     turn may be running without a visible busy row yet (a UserPromptSubmit
//     hook, a contended host), and an Escape sent into it aborts the turn
//     before the provider records the message (healthy-direct, 2026-10-15). A
//     look that fails is not evidence, so it sends nothing either.
func submitAndConfirm(sendSubmit func(attempt int) error, wake func(), busy func() (bool, error), mayResend func() (bool, error), sleep func(time.Duration)) (confirmed, sawIdle bool, sent int, err error) {
	// Baseline reading before the first send: an idle baseline lets send 0's
	// own polls confirm, while a busy or failed one leaves the pane needing
	// an idle reading first.
	watch := busyTransition{busy: busy}
	baselineBusy, _ := watch.observe()

	var lastErr error
	for send := 0; send < submitEnterMaxSends; send++ {
		var resend bool
		if send == 0 {
			// An interrupting submit is never sent into a running turn.
			resend = mayResend == nil || !baselineBusy
		} else {
			isBusy, confirmed := watch.observe()
			if confirmed {
				return true, true, sent, nil
			}
			// Busy without an idle reading yet: the turn running since before
			// this call has not finished. Never submit into it; keep watching.
			resend = !isBusy
			sleep(submitReEnterBackoff)
			if resend && mayResend != nil {
				waiting, lookErr := mayResend()
				resend = lookErr == nil && waiting
			}
		}
		if resend {
			// sent, not the loop index, is the attempt: a first submit held back
			// by a busy baseline goes out at a later send but is still the
			// first one that reaches the pane, and it carries the full sequence.
			if err := sendSubmit(sent); err != nil {
				if isLookRefusal(err) {
					// Never re-send into a permission prompt, or into a pane a
					// look could not read.
					return false, watch.seenIdle, sent, err
				}
				lastErr = err
				if sent > 0 {
					// An earlier send reached the pane and may have
					// submitted: a failed re-send leaves delivery in doubt.
					lastErr = fmt.Errorf("%w: re-send failed: %w", ErrNudgeSubmitUnconfirmed, err)
				}
				continue
			}
			sent++
			lastErr = nil // a later send succeeded; don't surface an earlier transient failure
			wake()
		}
		for poll := 0; poll < submitConfirmPollsPerSend; poll++ {
			if _, confirmed := watch.observe(); confirmed {
				return true, true, sent, nil
			}
			sleep(submitConfirmPollInterval)
		}
	}
	return false, watch.seenIdle, sent, lastErr
}

// busyTransition tracks the idle->busy transition that confirms a submit. A
// busy reading confirms only after an earlier reading showed the pane idle, so
// busy carried over from a turn started before the submit is never credited to
// it. A failed read counts as neither idle nor busy.
type busyTransition struct {
	busy     func() (bool, error)
	seenIdle bool
}

// observe reads the pane once and reports whether it is busy and whether that
// busy reading completes the transition.
func (b *busyTransition) observe() (isBusy, confirmed bool) {
	isBusy, err := b.busy()
	if err != nil {
		return false, false
	}
	if !isBusy {
		b.seenIdle = true
	}
	return isBusy, isBusy && b.seenIdle
}

// Staged-draft recovery bounds. The confirm window above totals ~2.4s, and a
// staged-draft TUI (codex, Claude) under load can take longer than that to
// ingest a large pasted prompt, such as codex's ~11KB startup nudge. Every
// submit in the window then lands inside the ingest and is swallowed, and the
// paste stays staged in the composer as its placeholder (stagedDraftMarkers)
// with the seat idle and its claim held. Recovery re-sends at a slower pace
// while that draft is visible, up to this bound.
const (
	submitDraftRecoverySends   = 8
	submitDraftRecoveryBackoff = time.Second
)

// stagedDraftMarker describes how a provider family's TUI shows a pasted draft
// that is still sitting unsubmitted in its composer.
type stagedDraftMarker struct {
	// promptPrefix starts the live composer line (the family's ready prompt).
	promptPrefix string
	// marker is the placeholder the composer renders for a staged paste.
	marker string
}

// stagedDraftMarkers lists the families whose staged-paste placeholder is
// known. codex collapses a large paste into "[Pasted Content N chars]" and
// Claude into "[Pasted text #N +M lines]" until it is submitted. A family
// without an entry never gets recovery submits. Every entry must also be
// submit-verify eligible: recovery runs only on the verified submit path.
// paneShowsDrainedComposer reads every entry too: a composer that still shows
// a placeholder has not drained.
var stagedDraftMarkers = map[string]stagedDraftMarker{
	"claude": {promptPrefix: "❯ ", marker: "[Pasted text #"},
	"codex":  {promptPrefix: codexPromptPrefix, marker: "[Pasted Content "},
}

func stagedDraftMarkerForFamily(family string) (stagedDraftMarker, bool) {
	m, ok := stagedDraftMarkers[family]
	return m, ok
}

// stagedDraftMarkerFor resolves target's staged-draft marker, identifying the
// provider family the same way submitVerifyEligible does.
func (t *Tmux) stagedDraftMarkerFor(target string) (stagedDraftMarker, bool) {
	if provider := t.providerEnv(target); provider != "" {
		return stagedDraftMarkerForFamily(sessionlog.ProviderFamily(provider))
	}
	for family, m := range stagedDraftMarkers {
		if t.targetLooksLikeProvider(target, family) {
			return m, true
		}
	}
	return stagedDraftMarker{}, false
}

// paneShowsStagedDraft reports whether the live composer holds m's staged-paste
// placeholder. The live composer is the LAST line starting with the prompt
// prefix plus the lines below it (wrapped continuation and footer). Earlier
// prompt lines are transcript, and the marker text anywhere above the composer
// (an agent printing it, an earlier message) does not count. With no prompt
// line on screen the composer cannot be read, so this reports false.
func paneShowsStagedDraft(lines []string, m stagedDraftMarker) bool {
	composer := -1
	for i, line := range lines {
		if matchesPromptPrefix(line, m.promptPrefix) {
			composer = i
		}
	}
	if composer < 0 {
		return false
	}
	for _, line := range lines[composer:] {
		if strings.Contains(line, m.marker) {
			return true
		}
	}
	return false
}

// paneSubmitObservation is one capture's reading of the pane: whether the agent
// shows its busy indicator and whether the composer still holds a staged draft.
type paneSubmitObservation struct {
	busy    bool
	drafted bool
}

// observeSubmit reads busy and staged-draft state from a single capture, so
// the two can never describe different moments.
func (t *Tmux) observeSubmit(target string, m stagedDraftMarker) (paneSubmitObservation, error) {
	lines, err := t.CapturePaneLines(target, promptObservationLines)
	if err != nil {
		return paneSubmitObservation{}, err
	}
	return paneSubmitObservation{
		busy:    paneContainsBusyIndicator(lines),
		drafted: paneShowsStagedDraft(lines, m),
	}, nil
}

// stagedDraftOutcome is the result of recoverStagedDraft.
type stagedDraftOutcome int

const (
	// stagedDraftUnresolved: recovery proved nothing. No draft was visible,
	// the pane read busy before any idle reading, the pane could not be read,
	// a send failed, or the bound ran out. The caller keeps its
	// unconfirmed-submit handling.
	stagedDraftUnresolved stagedDraftOutcome = iota
	// stagedDraftSubmittedBusy: the pane went busy after an idle reading, so
	// the submit landed.
	stagedDraftSubmittedBusy
	// stagedDraftCleared: after a re-send the draft left the composer but no
	// capture saw the busy indicator. The agent took the message, so this is
	// delivered-but-unobserved and must not be re-pasted.
	stagedDraftCleared
)

func (o stagedDraftOutcome) String() string {
	switch o {
	case stagedDraftSubmittedBusy:
		return "submitted-busy"
	case stagedDraftCleared:
		return "cleared-unobserved"
	default:
		return "unresolved"
	}
}

// recoverStagedDraft runs after submitEnterAndConfirm returned unconfirmed. It
// re-sends the submit only while one capture shows the composer still holding
// the staged draft AND the pane idle. That is the one state where another
// submit is provably safe: the draft is still in the composer, so the earlier
// submits did not take, and nothing is running that a re-sent Escape could
// interrupt. It stops as soon as the pane goes busy or the draft clears, and
// after submitDraftRecoverySends sends at most. It never sends when no draft
// was seen, so an idle pane with an empty composer (the ambiguous case where
// the submit may already have landed) keeps the old contract. Like
// submitEnterAndConfirm, it credits busy as the submit landing only after an
// idle reading: sawIdle reports whether the confirm window saw one, and any
// idle capture here counts too. A pane busy before any idle reading is still
// running a turn that began before the nudge, so recovery sends nothing and
// returns stagedDraftUnresolved, leaving the verdict to the caller's
// drained-composer check.
//
// All side effects are injected so the decision logic is unit-testable without
// a live tmux server.
func recoverStagedDraft(sawIdle bool, sendSubmit func(attempt int) error, wake func(), observe func() (paneSubmitObservation, error), sleep func(time.Duration)) stagedDraftOutcome {
	sawDraft := false
	for sends := 0; ; sends++ {
		obs, err := observe()
		switch {
		case err != nil:
			return stagedDraftUnresolved
		case obs.busy:
			if sawIdle {
				return stagedDraftSubmittedBusy
			}
			return stagedDraftUnresolved
		case !obs.drafted:
			if sawDraft {
				return stagedDraftCleared
			}
			return stagedDraftUnresolved
		}
		sawIdle, sawDraft = true, true
		if sends >= submitDraftRecoverySends {
			return stagedDraftUnresolved
		}
		// recoverStagedDraft runs after the confirm window already sent the
		// submit, so every send here is a retry.
		if err := sendSubmit(sends + 1); err != nil {
			return stagedDraftUnresolved
		}
		wake()
		sleep(submitDraftRecoveryBackoff)
	}
}

// paneBusy reports whether the target pane shows an active processing indicator
// (Claude's live spinner / "esc to interrupt"). Used to confirm a submitted turn.
func (t *Tmux) paneBusy(target string) (bool, error) {
	lines, err := t.CapturePaneLines(target, promptObservationLines)
	if err != nil {
		return false, err
	}
	return paneContainsBusyIndicator(lines), nil
}

// submitVerifyEligible reports whether the target runs a provider whose busy
// indicator is reliable enough to confirm a submit.
func (t *Tmux) submitVerifyEligible(target string) bool {
	if provider := t.providerEnv(target); provider != "" {
		return submitVerifyEligibleFamily(sessionlog.ProviderFamily(provider))
	}
	return t.sniffVerifyEligibleFamily(target) != ""
}

// sniffVerifyEligibleFamily is the first submitVerifyEligibleFamilies entry
// whose process target's pane runs, or "" when it runs none: how a pane
// without GC_PROVIDER (ad hoc sessions, some test harnesses) is identified.
func (t *Tmux) sniffVerifyEligibleFamily(target string) string {
	for _, family := range submitVerifyEligibleFamilies {
		if t.targetLooksLikeProvider(target, family) {
			return family
		}
	}
	return ""
}

// submitVerifyEligibleFamilies are the provider families whose busy indicator
// paneContainsBusyIndicator can actually read: claude (its spinner/elapsed-timer
// footer, the confirmed ga-bwm failure) and codex, whose TUI shows the same
// "esc to interrupt" string that function has always matched.
//
// Eligibility is what makes an unconfirmed submit an ERROR instead of a silent
// success, and that is the point for codex: the best-effort fallback reports
// delivery as soon as the keys reach tmux, so the queue acks and DELETES an item
// whose paste may still be sitting unsubmitted in the composer — the nudge is
// then gone with nothing to retry. With verification, an unconfirmed submit
// requeues under the existing attempt cap instead.
//
// Adding a family here is a promise about its busy indicator: a provider whose
// indicator is unreadable would report every delivery as unconfirmed and burn
// the queue's attempts re-pasting messages that already landed.
//
// The list is also the leaf's busy-trust policy (busyReadingTrusted): only a
// listed family's busy reading reaches SnapshotIdle and TurnRunning callers,
// so listing a family makes callers that wait out a (false, nil) SnapshotIdle
// begin waiting on that family's indicator.
var submitVerifyEligibleFamilies = []string{"claude", "codex"}

func submitVerifyEligibleFamily(family string) bool {
	for _, eligible := range submitVerifyEligibleFamilies {
		if family == eligible {
			return true
		}
	}
	return false
}

// busyReadingTrusted reports whether family is one whose busy reading from the
// pane scan this leaf reports to its callers: the families listed in
// submitVerifyEligibleFamilies. For those families a busy reading means the
// capture contains a busy-indicator string, usually the live indicator but
// possibly a stale frame or transcript text. The list is policy, not a
// property of the scan, which does not tell families apart:
// paneContainsBusyIndicator also matches Gemini's cancel and shell-tool
// strings. For every other family, and a pane whose family cannot be told,
// SnapshotIdle and TurnRunning report [runtime.ErrIdleIndeterminate] instead
// of a busy reading, so no caller needs to know which families are trusted.
func busyReadingTrusted(family string) bool {
	return submitVerifyEligibleFamily(family)
}

// busyTrustFamily is target's provider family for busyReadingTrusted,
// resolved as submitVerifyEligible resolves it: the pane's GC_PROVIDER, else
// the first submitVerifyEligibleFamilies entry its process runs, else "" for
// a pane whose family cannot be told. SnapshotIdle and TurnRunning both take
// it, so they trust the same panes. A GC_PROVIDER read that fails, rather
// than finding the variable unset, is an error: the family is unknown, not
// untrusted, so the reading is a failed observation, not
// [runtime.ErrIdleIndeterminate].
func (t *Tmux) busyTrustFamily(target string) (string, error) {
	provider, err := t.GetEnvironment(target, "GC_PROVIDER")
	if err != nil && !errors.Is(err, errEnvUnset) {
		return "", fmt.Errorf("reading the provider family: %w", err)
	}
	if provider = strings.TrimSpace(provider); provider != "" {
		return sessionlog.ProviderFamily(provider), nil
	}
	return t.sniffVerifyEligibleFamily(target), nil
}

// nudgeSubmitKeySequence resolves target's declared submit key sequence (see
// nudgeSubmitKeySequences), identifying the provider family the same way
// submitVerifyEligible and shouldSendEscapeBeforeEnter do: prefer the
// GC_PROVIDER pane environment variable, falling back to a process-name
// sniff for panes without it (ad hoc sessions, some test harnesses).
func (t *Tmux) nudgeSubmitKeySequence(target string) []string {
	return nudgeSubmitKeySequenceForFamily(t.nudgeSubmitFamily(target))
}

// nudgeSubmitFamily is the provider family nudgeSubmitKeySequence resolves
// for target, or "" for a pane it cannot identify.
func (t *Tmux) nudgeSubmitFamily(target string) string {
	if provider := t.providerEnv(target); provider != "" {
		return sessionlog.ProviderFamily(provider)
	}
	for family := range nudgeSubmitKeySequences {
		if t.targetLooksLikeProvider(target, family) {
			return family
		}
	}
	return ""
}

// nudgeSubmitKeySettle is the pause between successive keys within a
// multi-key submit sequence (e.g. a hypothetical Escape-then-Enter entry) —
// long enough for the TUI to process the first key's effect before the next
// arrives, short enough not to meaningfully lengthen the existing submit
// budget. Not used when the sequence has a single key (today's default for
// every family), so it changes no existing timing.
const nudgeSubmitKeySettle = 100 * time.Millisecond

// sendNudgeSubmitSequence sends target's declared provider-family submit key
// sequence as an ordered series of tmux send-keys calls, pausing
// nudgeSubmitKeySettle between keys. Returns the first error encountered;
// remaining keys are not sent after an error, matching sendEnter's previous
// single-key contract (the caller decides how to react to a failed submit).
func (t *Tmux) sendNudgeSubmitSequence(ctx context.Context, target string, keys []string) error {
	for i, key := range keys {
		if i > 0 {
			time.Sleep(nudgeSubmitKeySettle)
		}
		if _, err := t.runCtx(ctx, "send-keys", "-t", paneTarget(target), key); err != nil {
			return err
		}
	}
	return nil
}

// NudgeSession sends a message to a Claude Code session reliably.
// This is the canonical way to send messages to Claude sessions.
// Uses: literal mode + 500ms debounce + separate Enter.
// After sending, triggers SIGWINCH to wake Claude in detached sessions.
// Verification is the Witness's job (AI), not this function.
//
// If the agent TUI hasn't initialized yet (cold startup), retries with backoff
// up to NudgeReadyTimeout before giving up. See sendKeysLiteralWithRetry.
//
// IMPORTANT: Nudges to the same session are serialized to prevent interleaving.
// If multiple goroutines try to nudge the same session concurrently, they will
// queue up and execute one at a time. This prevents garbled input when
// SessionStart hooks and nudges arrive simultaneously.
//
// It never types into a pending permission prompt: under the lock it checks
// the pane before the first key, again immediately before the paste, and
// again immediately before every submit key, and returns an error wrapping
// runtime.ErrPendingInteraction when a prompt is showing, or the capture error
// when a check cannot read the pane (#2892).
func (t *Tmux) NudgeSession(session, message string) error {
	return t.nudgeSessionCtx(context.Background(), session, message)
}

// nudgeSessionCtx is NudgeSession under ctx (and a fenced operation's guard).
func (t *Tmux) nudgeSessionCtx(ctx context.Context, session, message string) error {
	return t.nudgeSession(
		ctx,
		session,
		message,
		t.sendKeysLiteralWithRetry,
		func(target string) bool { return t.shouldSendEscapeBeforeEnter(target) },
		func(target string) []string { return t.nudgeSubmitKeySequence(target) },
		t.pendingPromptRecheck(session),
		true,
	)
}

// pendingPromptRecheck returns NudgeSession's under-the-lock look for a
// permission prompt or question dialog. A capture that fails refuses the nudge
// as a prompt on screen does, the way NudgeNow's first check refuses a pane it
// cannot read: what the look cannot see may be a prompt, and Enter on one
// approves the tool call or answers the question. The capture error stays
// wrapped, so a session that is gone is still recognized as gone.
func (t *Tmux) pendingPromptRecheck(session string) func(target string) error {
	return func(target string) error {
		err := t.checkNoApprovalPromptIn(session, target)
		if err == nil || errors.Is(err, runtime.ErrPendingInteraction) {
			return err
		}
		return fmt.Errorf("%w in session %q before sending keys: %w", errPromptLookFailed, session, err)
	}
}

// nudgeStartupSession sends the initial startup prompt. Copilot startup
// prompts use provider-safe paste chunks so its TUI keeps the text inline.
func (t *Tmux) nudgeStartupSession(session, message string) error {
	return t.nudgeStartupSessionWithLimits(session, message, t.limits())
}

type startupLimitsKey struct{}

// The initial prompt shares the launch budget, including retries of each
// paste chunk. Independent nudges read the latest published limits.
func (t *Tmux) nudgeLimits(ctx context.Context) SessionLimits {
	if limits, ok := ctx.Value(startupLimitsKey{}).(SessionLimits); ok {
		return limits
	}
	return t.limits()
}

func (t *Tmux) nudgeStartupSessionWithLimits(session, message string, limits SessionLimits) error {
	return t.nudgeSession(
		context.WithValue(context.Background(), startupLimitsKey{}, limits),
		session,
		message,
		func(ctx context.Context, target, text string, timeout time.Duration) error {
			return t.sendStartupKeysLiteralWithRetry(ctx, target, text, t.providerEnv(target), timeout)
		},
		func(target string) bool { return t.shouldSendEscapeBeforeEnter(target) },
		func(target string) []string { return t.nudgeSubmitKeySequence(target) },
		nil,
		false,
	)
}

// errPromptLookFailed marks a look for a permission prompt that could not read
// the pane.
var errPromptLookFailed = errors.New("could not check for a pending permission prompt")

// isLookRefusal reports whether err is a look's refusal of a nudge: a
// permission prompt on screen, or a pane the look could not read.
func isLookRefusal(err error) bool {
	return errors.Is(err, runtime.ErrPendingInteraction) || errors.Is(err, errPromptLookFailed)
}

// nudgePromptGuard takes a nudge's looks for a permission prompt (#2892) or
// question dialog (#8150): under the nudge lock before the first key,
// immediately before every key of the composer clear, immediately before the
// paste, and immediately before every submit key. A look that finds one, or
// cannot read the pane, aborts the nudge with no further keys sent: text typed
// into a prompt is read as menu input, and Enter picks its highlighted option.
type nudgePromptGuard struct {
	session, target string
	// look returns a refusal (see isLookRefusal) when a prompt is on screen
	// or the pane cannot be read. Nil skips the looks.
	look func(target string) error
	// submitsSent counts the submits the looks let through.
	submitsSent int
}

// check takes one look.
func (g *nudgePromptGuard) check() error {
	if g.look == nil {
		return nil
	}
	return g.look(g.target)
}

// submit takes a look, then sends the submit keys with send.
func (g *nudgePromptGuard) submit(send func() error) error {
	if err := g.check(); err != nil {
		return err
	}
	g.submitsSent++
	return send()
}

// refused returns what the nudge reports for err, a look's refusal. A refusal
// before the first submit leaves the message in the input box, unsent, and
// stands. One only before a re-send stops the re-sends, and the submit is
// reported unconfirmed instead: the first submit may already have delivered
// the message.
func (g *nudgePromptGuard) refused(err error) error {
	if g.submitsSent == 0 {
		return err
	}
	return fmt.Errorf("%w: session %q: not re-sent: %s", ErrNudgeSubmitUnconfirmed, g.session, err.Error())
}

// noPendingPrompt, when set, is checked under the nudge lock before the first
// key, immediately before every key of the composer clear, immediately before
// the paste, and immediately before every submit key; its error aborts the
// nudge with no further keys sent.
//
// guardTurn makes a nudge whose submit keys would interrupt a running turn
// (Codex's Escape-led submit, see submitSequenceInterrupts) wait for the
// agent's composer to be idle before it types anything, and defer with an
// error wrapping runtime.ErrSessionBusy, nothing typed, when a turn is still
// running at the end of that wait (see awaitIdleComposerBeforeTyping). The
// startup nudge does not take that wait (the start's own readiness wait
// precedes it); like every nudge, it still never sends an interrupting
// submit into a turn its confirm loop sees running (see submitAndConfirm).
// A message whose submit that loop held back for its whole window is cleared
// from the composer, and the nudge defers with runtime.ErrSessionBusy as well
// (see clearHeldDraft).
func (t *Tmux) nudgeSession(
	ctx context.Context,
	session, message string,
	sendText func(context.Context, string, string, time.Duration) error,
	shouldSendEscape func(string) bool,
	submitKeySequence func(string) []string,
	noPendingPrompt func(target string) error,
	guardTurn bool,
) error {
	// Serialize nudges to this session to prevent interleaving.
	// Use a timed lock to avoid permanent blocking if a previous nudge hung.
	limits := t.nudgeLimits(ctx)
	if !acquireNudgeLock(session, limits.NudgeLockTimeout) {
		return fmt.Errorf("%w: nudge lock timeout for session %q: previous nudge may be hung", runtime.ErrNudgeNotSent, session)
	}
	defer releaseNudgeLock(session)

	// Resolve the agent's pane once for the whole nudge, never the focused
	// pane: a human's split or window may be active, even one running the
	// same CLI.
	target, err := t.agentInputTarget(session)
	if err != nil {
		return err
	}

	// A human may have scrolled this pane into copy-mode (the ga-c4w wheel
	// binding); exit it first so the keystrokes below reach the program
	// instead of being swallowed by copy-mode. Mirrors SendKeysDebounced.
	t.cancelCopyModeIfParked(ctx, target)

	// Snapshot genuine activity BEFORE the first keystroke, and stamp the poke
	// only once delivery is actually confirmed (see delivered below). This
	// mirrors recordPoke/GetSessionActivity (see discountPokeActivity) so gc's
	// own nudge keystrokes don't inflate last_active, but captures prior up
	// front and stamps `at` after the LAST keystroke: submitEnterAndConfirm's
	// polling can burn several seconds — longer than pokeEcho — so stamping at
	// entry would let the final Enter's echo land outside the discount window.
	// pokePrior also carries a still-unanswered earlier poke's baseline forward
	// so chained nudges inside pokeGrace don't record gc's own echo as prior.
	commitPoke := t.beginPoke(session)
	delivered := false
	defer func() {
		if delivered {
			commitPoke()
		}
	}()

	// Wake a detached pane BEFORE the first send. A fully-detached pool TUI
	// (e.g. grok, never observed by a client) may not be servicing its event
	// loop, so the initial paste is silently dropped at the application layer
	// even though tmux delivers the bytes (no error). SIGWINCH kicks the
	// render/input loop so the paste is actually consumed. The post-send wake
	// below remains for the submit Enter.
	t.WakePaneIfDetached(session, target)

	// The submit keys this nudge ends with. When they would interrupt a
	// running turn, nothing is typed until the composer reads idle.
	submitKeys := submitKeySequence(target)
	interrupts := submitSequenceInterrupts(submitKeys)
	if guardTurn && interrupts {
		if err := t.awaitIdleComposerBeforeTyping(session, target, submitKeys); err != nil {
			return err
		}
	}

	// A permission prompt may have appeared since the caller last looked
	// (the lock wait alone can take seconds): nothing may be typed into it.
	prompt := &nudgePromptGuard{session: session, target: target, look: noPendingPrompt}
	firstLookAt := time.Now()
	if err := prompt.check(); err != nil {
		if noPendingPrompt != nil && t.shadowing() {
			t.shadowTypingGateNow(session, err, firstLookAt)
		}
		return err
	}

	// 0. Dismiss any blocking mid-session dialog first. The token-ceiling
	// resume selector, the periodic feedback prompt, and the provider
	// session-limit chooser all absorb the next text input instead of
	// passing it to the prompt, so a nudge sent into one is lost. Single
	// peek, so a mid-turn session costs one capture-pane and no delay. This
	// step is best-effort and never aborts the nudge on a peek/dismiss error
	// (see dismissMidSessionDialogBeforeNudge).
	if t.dismissMidSessionDialogBeforeNudge(ctx, target) {
		// Give the TUI a beat to retire the dialog before pasting, so the
		// message lands at the prompt rather than in a closing overlay.
		time.Sleep(midSessionDialogSettleDelay)
	}

	// 1. Clear any pending input already sitting on the line before pasting,
	// mirroring SendKeysReplace (send-keys C-u). Without this, an earlier
	// nudge's undelivered draft — e.g. a lost submit Enter (ga-bwm) — stays in
	// the input box, and this paste concatenates on top of it instead of
	// replacing it: stacked injections merge into one draft that Claude's TUI
	// does not treat as a clean single-line submit (ra-3x46cy finding 2).
	//
	// For Claude the whole draft is cleared and verified: one Ctrl-U removes
	// only one wrapped row there, and a prompt Claude restored after an early
	// interrupt is usually several rows (see clearInputBeforePaste).
	//
	// Skip the clear when a client is attached, or when the probe cannot
	// tell: a human may be mid-keystroke, and silently wiping their
	// in-progress input is worse than the concatenation this clear otherwise
	// prevents (#5192).
	//
	// Every key of the clear is preceded by a look for a permission prompt
	// or question dialog: one that opened since the look above owns the
	// pane's input, and a Ctrl-U meant for the input box would reach it
	// (#8150).
	if attached, err := t.SessionAttachedWithError(session); err == nil && !attached {
		if err := t.clearInputBeforePaste(ctx, session, target, prompt.check); err != nil {
			return err
		}
	}

	// 1.5. Dismiss Claude Code's post-turn feedback survey if it is parked on
	// the pane (ga-zg7fjq). A parked survey reads idle to WaitForIdle (no
	// busy indicator, composer prefix still matches), so this cannot be
	// gated on an idle-wait failure the way DismissModelSwitchModalIfPresent
	// is in Provider.Nudge -- it must run unconditionally, here.
	if err := t.dismissFeedbackSurveyModalIn(ctx, session, target); err != nil {
		return fmt.Errorf("dismissing feedback survey before nudge: %w", err)
	}

	// 2. Send text in literal mode with retry on transient errors, after a
	// last look for a permission prompt: the clear and the survey check above
	// take time, and a paste into a prompt is read as menu input.
	//
	// Under the shadow switch, the program's record is read once, just
	// before that last look so the read never widens the gap between the
	// look and the paste: it is the typing gate's comparison and the
	// baseline the delivery is confirmed against.
	var shadowReading runtime.ProgramStatus
	shadowReadOK := false
	if t.shadowing() {
		shadowReading, shadowReadOK = t.shadowRead(session)
	}
	lookAt := time.Now()
	lookErr := prompt.check()
	shadowBase, shadowed := runtime.ProgramBaseline{}, false
	if shadowReadOK {
		if noPendingPrompt != nil {
			t.shadowTypingGate(session, lookErr, lookAt, shadowReading)
		}
		shadowBase, shadowed = shadowReading.Baseline(), lookErr == nil
	}
	if lookErr != nil {
		return lookErr
	}
	// The provider's own record of this delivery is read from here on (see
	// unobservedSubmitVerdict).
	typedAt := time.Now()
	if err := sendText(ctx, target, message, limits.NudgeReadyTimeout); err != nil {
		return err
	}

	// 3. Wait for paste to complete (tested, required). Kimi's TUI can take
	// longer to accept large pasted prompts in detached panes.
	time.Sleep(t.nudgeSubmitDebounce(target))

	// 4. Send Escape only for TUIs where it's an insert-mode escape, not a
	// semantic input key. Claude, Codex, Gemini, and OpenCode all treat
	// Escape as a semantic control key in some busy states, so default submit
	// must not synthesize it for them.
	if shouldSendEscape(target) {
		// See: https://github.com/anthropics/gastown/issues/307
		_, _ = t.runCtx(ctx, "send-keys", "-t", paneTarget(target), "Escape")
		time.Sleep(100 * time.Millisecond)
	}

	// 5. Wake detached panes before Enter. Some TUIs accept pasted input while
	// detached but drop the submit key until a terminal resize wakes their loop.
	t.WakePaneIfDetached(session, target)

	// 6. Send the provider's declared submit key sequence (see
	// nudgeSubmitKeySequences — default plain Enter) and, for providers with
	// a reliable busy indicator, confirm the draft actually submitted —
	// re-sending the sequence only while the pane stays idle. A lost submit
	// (raced against the paste or a detached-pane wake) is the ga-bwm
	// "drafted but not submitted" stall; confirming here removes the town's
	// dependence on an external observer re-kicking the session. When that
	// window expires with the paste still staged in the composer, families
	// with a known staged-draft marker get a slower, bounded recovery
	// (recoverStagedDraft). Providers without a reliable indicator keep
	// best-effort delivery.
	//
	// RE-SEND HAZARD: a submit sequence that leads with Escape is safe to
	// repeat only while the message still waits in an idle composer. If the
	// first attempt submitted, a re-sent Escape is an INTERRUPT for the very
	// TUIs that need the Escape (codex reads it as cancel), and it kills the
	// turn it just started. The pane's busy row is not enough to tell: a
	// Codex turn can run for seconds before it draws one (its
	// UserPromptSubmit hook runs first, and a contended host draws late), and
	// an Escape in that window aborts the turn before Codex records the
	// message (healthy-direct, 2026-10-15: turn_aborted 1609 ms in, the
	// marker never recorded, the submit reported delivered). So the verified
	// path sends an interrupting sequence again only when a look right before
	// the send shows the message still in an idle composer (mayResend below,
	// see submitAndConfirm). The best-effort fallback below and NudgePane's
	// retry loop do NOT look, so their retries send the commit key alone
	// (nudgeSubmitRetryKeySequence): a lone Enter cannot interrupt a turn.
	// The same derivation covers every retry on the verified path, where the
	// look still guards against re-sending into a pane that already submitted.
	//
	// Every submit is preceded by a look for a permission prompt: Enter on
	// one picks its highlighted option (see nudgePromptGuard.refused).
	sendSubmit := func(attempt int) error {
		keys := submitKeys
		if attempt > 0 {
			keys = nudgeSubmitRetryKeySequence(submitKeys)
		}
		return prompt.submit(func() error { return t.sendNudgeSubmitSequence(ctx, target, keys) })
	}
	wake := func() { t.WakePaneIfDetached(session, target) }
	if t.submitVerifyEligible(target) {
		busy := func() (bool, error) { return t.paneBusy(target) }
		var mayResend func() (bool, error)
		if interrupts {
			// An interrupting submit is held and sent on the live screen's
			// turn state alone (turnRunning), so a stale busy row in the
			// scrollback cannot hold it back for good.
			family := t.nudgeSubmitFamily(target)
			busy = func() (bool, error) { return t.turnRunning(target, family) }
			mayResend = func() (bool, error) { return t.submitStillWaiting(target, family) }
			if shadowed {
				mayResend = t.shadowResendLook(session, shadowBase, mayResend)
			}
		}
		confirmed, sawIdle, sent, err := submitAndConfirm(sendSubmit, wake, busy, mayResend, time.Sleep)
		if shadowed && err == nil && sent > 0 {
			verdict := runtime.ProgramVerdictUnconfirmed
			if confirmed {
				verdict = runtime.ProgramVerdictConfirmed
			}
			t.shadowSubmit(session, shadowBase, verdict, time.Now())
		}
		if isLookRefusal(err) {
			delivered = prompt.submitsSent > 0
			return prompt.refused(err)
		}
		if err != nil {
			return fmt.Errorf("failed to send submit sequence: %w", err)
		}
		if sent == 0 {
			// Every round found a turn running (or no message waiting), so the
			// interrupting submit was never sent: the message sits typed in
			// the composer, undelivered. It is gc's own draft, so it is
			// cleared even with a client attached, and the nudge is then
			// deferred like one that typed nothing (runtime.ErrSessionBusy):
			// a deferring caller queues it, and the startup ladder re-runs it.
			// A draft that will not clear is still typed, so that nudge is
			// neither a deferral nor a submit in doubt (errNudgeSubmitHeld).
			// The clear's error is kept in the text only: a sentinel it
			// carries (a permission prompt, a pane gone) would tell a caller
			// that nothing was typed.
			if err := t.clearHeldDraft(ctx, target, prompt.check); err != nil {
				return fmt.Errorf("%w: session %q: a turn held its submit keys (%s) back, and clearing the typed message failed: %s",
					errNudgeSubmitHeld, session, strings.Join(submitKeys, " "), err.Error())
			}
			return fmt.Errorf("%w: session %q: a turn was running when the message was ready to submit, so its submit keys (%s) were held back and the typed message was cleared",
				runtime.ErrSessionBusy, session, strings.Join(submitKeys, " "))
		}
		delivered = true
		if !confirmed {
			// An auth-dead pane never goes busy and answers every prompt with
			// a banner in 0s, so it drains its composer and would read as
			// delivered-but-unobserved below, or as a lost submit that a
			// resend might fix. Neither is true: no retry clears it. Look for
			// the banner first, on this already-failed path only, so the
			// confirmed hot path pays nothing. Only the reply region of this
			// submit is searched (authBannerRegion): an older banner, the
			// composer, and the nudge's own echoed text are not evidence.
			// Known limit of the no-echo fallback: with no echo visible, a
			// banner from an earlier turn within authBannerTailLines rows of
			// the composer still counts, even when the draft is staged.
			if lines, capErr := t.CapturePaneLines(target, promptObservationLines); capErr == nil && paneContainsAuthFailure(authBannerRegion(lines, message)) {
				return fmt.Errorf("%w: session %q", ErrNudgeSubmitAuthFailed, session)
			}
			// The window may have expired inside a large paste's ingest with
			// every submit swallowed, leaving the draft staged in the
			// composer. Where the family's staged-draft marker is known,
			// re-send while that draft is visible (recoverStagedDraft). Skip
			// it when a client is attached or the probe cannot tell, for the
			// same reason the C-u clear above is skipped: a human may be
			// composing, and a re-sent submit would send their draft. A pane
			// that never read idle is still running an earlier turn, so
			// recovery leaves it to the drained-composer check below.
			if marker, ok := t.stagedDraftMarkerFor(target); ok {
				if attached, err := t.SessionAttachedWithError(session); err == nil && !attached {
					observe := func() (paneSubmitObservation, error) { return t.observeSubmit(target, marker) }
					switch recoverStagedDraft(sawIdle, sendSubmit, wake, observe, time.Sleep) {
					case stagedDraftSubmittedBusy:
						return nil
					case stagedDraftCleared:
						return t.unobservedSubmitVerdict(session, typedAt, message)
					}
					// stagedDraftUnresolved falls through to the handling below.
				}
			}
			// Do NOT collapse this to nil: a caller that treats nil as "clean
			// delivery" would ack a queued nudge for a message that may still
			// be sitting drafted-but-unsubmitted in the pane. Surfacing this
			// as an error leaves the item unacked, so it requeues after the
			// normal retry delay and spends one of its bounded attempts —
			// the same handling as any other delivery failure — instead of
			// silently losing the nudge.
			//
			// One extra capture here, on the already-failed path only: check
			// whether the composer actually drained before concluding the
			// submit itself is in doubt. A drained composer is positive
			// evidence the Enter reached the pane and the agent consumed it —
			// only the busy-state OBSERVATION missed it — so that case must be
			// reported as proven delivery, not requeued as a failure.
			if lines, capErr := t.captureInputLines(target); capErr == nil && paneShowsDrainedComposer(lines) {
				return t.unobservedSubmitVerdict(session, typedAt, message)
			}
			return fmt.Errorf("%w: session %q", ErrNudgeSubmitUnconfirmed, session)
		}
		return nil
	}
	// Fallback: best-effort single delivery (unchanged historical behavior).
	// This family has no busy-state indicator AT ALL — confirmation is
	// structurally impossible, not merely unobserved. Reporting every
	// successful send as ErrNudgeSubmitUnconfirmed (the verified path's
	// signal for "the submit MAY have failed, please retry") was tried and
	// reverted here: this branch's callers (the queue drain in
	// cmd/gc/cmd_nudge.go, mail-notify dedup) treat that error as a genuine
	// delivery failure and re-enqueue/resend, so a family that can never
	// confirm would have every successful nudge duplicated and eventually
	// dead-lettered. Instead, keep reporting success on send and record a
	// best-effort diagnostic (see recordUnconfirmedSubmit) so the gap is
	// observable without corrupting the retry contract.
	var lastErr error
	for attempt := 0; attempt < submitEnterMaxSends; attempt++ {
		if attempt > 0 {
			time.Sleep(submitReEnterBackoff)
		}
		if err := sendSubmit(attempt); err != nil {
			if isLookRefusal(err) {
				return prompt.refused(err)
			}
			lastErr = err
			continue
		}
		// 7. Wake again so the submitted turn is processed promptly.
		wake()
		delivered = true
		if shadowed {
			t.shadowSubmit(session, shadowBase, runtime.ProgramVerdictNone, time.Now())
		}
		t.recordUnconfirmedSubmit(session, message)
		return nil
	}
	return fmt.Errorf("failed to send submit sequence after %d attempts: %w", submitEnterMaxSends, lastErr)
}

// recordUnconfirmedSubmit persists a best-effort diagnostic artifact when a
// nudge submit was sent on a provider family with no busy-state indicator,
// so delivery could not be confirmed (see the fallback branch of
// NudgeSession above). This is deliberately separate from the retry/error
// contract: the send is still reported as successful to the caller, since
// treating it as a retryable failure would duplicate every delivery for
// these provider families (see the comment above the call site). Disabled
// (no-op) when RuntimeDir is unset. An I/O error is NOT swallowed: it is
// warned on stderr, because the caller's decision to report success rests
// entirely on this artifact existing, and a discarded write error leaves the
// operation returning success with neither confirmation nor evidence.
func (t *Tmux) recordUnconfirmedSubmit(session, message string) {
	var b strings.Builder
	fmt.Fprintf(&b, "session: %s\n", session)
	b.WriteString("cause: submit delivered but not confirmed (no busy-state indicator for this provider family)\n")
	writeDiagnosticTextBlock(&b, "--- nudge text ---\n", message)

	if _, err := writeSessionDiagnosticFile(t.cfg.RuntimeDir, session, "nudge-unconfirmed.log", b.String()); err != nil {
		fmt.Fprintf(os.Stderr, "warning: session %q diagnostic nudge-unconfirmed.log not written: %v\n", session, err)
	}
}

// NudgePane sends a message to a specific pane reliably.
// Same pattern as NudgeSession but targets a pane ID (e.g., "%9") instead of session name.
// After sending, triggers SIGWINCH to wake Claude in detached sessions.
// Nudges to the same pane are serialized to prevent interleaving.
func (t *Tmux) NudgePane(pane, message string) error {
	// Serialize nudges to this pane to prevent interleaving.
	// Use a timed lock to avoid permanent blocking if a previous nudge hung.
	if !acquireNudgeLock(pane, t.limits().NudgeLockTimeout) {
		return fmt.Errorf("nudge lock timeout for pane %q: previous nudge may be hung", pane)
	}
	defer releaseNudgeLock(pane)

	// See NudgeSession for why prior is captured before the first keystroke
	// (via pokePrior, which also carries a still-unanswered earlier poke's
	// baseline forward) and the poke stamped only on confirmed delivery.
	commitPoke := t.beginPoke(pane)
	delivered := false
	defer func() {
		if delivered {
			commitPoke()
		}
	}()

	// 1. Send text in literal mode with retry on transient errors
	if err := t.sendKeysLiteralWithRetry(context.Background(), pane, message, t.limits().NudgeReadyTimeout); err != nil {
		return err
	}

	// 2. Wait 500ms for paste to complete (tested, required)
	time.Sleep(500 * time.Millisecond)

	// 3. See NudgeSession for why Escape is provider-specific.
	if t.shouldSendEscapeBeforeEnter(pane) {
		_, _ = t.run("send-keys", "-t", paneTarget(pane), "Escape")
		time.Sleep(100 * time.Millisecond)
	}

	// 4. Wake detached panes before Enter. See NudgeSession for why this
	// happens before and after submit.
	t.WakePaneIfDetached(pane, pane)

	// 5. Send the provider's declared submit key sequence with retry
	// (critical for message submission). See NudgeSession/nudgeSubmitKeySequences.
	submitKeys := t.nudgeSubmitKeySequence(pane)
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		keys := submitKeys
		if attempt > 0 {
			keys = nudgeSubmitRetryKeySequence(submitKeys)
		}
		if err := t.sendNudgeSubmitSequence(context.Background(), pane, keys); err != nil {
			lastErr = err
			continue
		}
		// 6. Wake again so the submitted turn is processed promptly.
		t.WakePaneIfDetached(pane, pane)
		delivered = true
		return nil
	}
	return fmt.Errorf("failed to send submit sequence after 3 attempts: %w", lastErr)
}

func (t *Tmux) shouldSendEscapeBeforeEnter(target string) bool {
	provider, err := t.GetEnvironment(target, "GC_PROVIDER")
	if err == nil && providerEnvSkipsEscape(provider) {
		return false
	}
	if t.targetLooksLikeNoEscapeProvider(target) {
		return false
	}
	return true
}

func providerEnvSkipsEscape(provider string) bool {
	family := sessionlog.ProviderFamily(provider)
	for _, noEscape := range providersSkippingEscapeBeforeEnter {
		if family == noEscape {
			return true
		}
	}
	return false
}

func (t *Tmux) targetLooksLikeNoEscapeProvider(target string) bool {
	return t.targetLooksLikeAnyProvider(target, providersSkippingEscapeBeforeEnter...)
}

func (t *Tmux) nudgeSubmitDebounce(target string) time.Duration {
	provider := t.providerEnv(target)
	if provider == "kimi" || (provider == "" && t.targetLooksLikeProvider(target, "kimi")) {
		return 1500 * time.Millisecond
	}
	return 500 * time.Millisecond
}

func (t *Tmux) targetLooksLikeProvider(target, provider string) bool {
	return t.targetLooksLikeAnyProvider(target, provider)
}

func (t *Tmux) targetLooksLikeAnyProvider(target string, providers ...string) bool {
	pid, err := t.GetPanePID(target)
	if err != nil || strings.TrimSpace(pid) == "" {
		return false
	}
	names := proctable.ProcessNameSet(providers)
	if len(names) == 0 {
		return false
	}
	processes, err := t.readPaneProcesses(pid)
	if err != nil {
		return false
	}
	return paneRuntimeState{PID: pid}.processAlive(names, processes)
}

// AcceptStartupDialogs dismisses all Claude Code startup dialogs that can block
// automated sessions. Delegates to the shared [runtime.AcceptStartupDialogs]
// with tmux-specific peek and send-keys callbacks.
//
// Call this after starting Claude and waiting for it to initialize (WaitForCommand),
// but before sending any prompts. Idempotent: safe to call on sessions without dialogs.
func (t *Tmux) AcceptStartupDialogs(ctx context.Context, sess string) error {
	return t.DismissKnownDialogs(ctx, sess, 8*time.Second)
}

// DismissKnownDialogs dismisses known trust, permissions, and rate-limit
// dialogs using a bounded timeout.
func (t *Tmux) DismissKnownDialogs(ctx context.Context, sess string, timeout time.Duration) error {
	// Gate external-CLAUDE.md-import auto-acceptance to imports within the
	// pane's own repository; an import that escapes the repo is left for a
	// human. Both lookups are best-effort: if either fails, the trust root
	// stays empty and the external-imports modal is left unaccepted.
	paneDir, _ := t.GetPaneWorkDir(sess)
	trustRoot := runtime.WorkspaceImportTrustRoot(ctx, paneDir)
	// Resolve the agent pane once: the dialogs are the agent's, and keys sent
	// to the active pane would land in a human's split or window.
	target, err := t.agentPaneTarget(sess)
	if err != nil {
		return err
	}
	return runtime.AcceptStartupDialogsWithTimeout(ctx, timeout,
		func(lines int) (string, error) { return t.CapturePane(target, lines) },
		func(keys ...string) error {
			for _, k := range keys {
				if _, err := t.runCtx(ctx, "send-keys", "-t", target, k); err != nil {
					return err
				}
			}
			return nil
		},
		runtime.WithTrustedImportRoot(trustRoot),
	)
}

// modelSwitchDismissConfirmDelay lets the model-switch modal register the
// selection move before the confirm keypress, so Enter does not race the Down.
const modelSwitchDismissConfirmDelay = 150 * time.Millisecond

// dismissModelSwitchModal dismisses the Codex/GPT mid-session "approaching rate
// limits — switch to a cheaper model?" modal by selecting "Keep current model"
// (Down off the default "Switch" option, then Enter). It is a no-op unless the
// high-confidence runtime.ContainsModelSwitchModal matcher fires, so it never
// sends stray keystrokes into ordinary working panes. Side effects are injected
// so the decision is unit-testable without a live tmux server. Returns whether
// the modal was present (i.e. a dismiss was attempted).
func dismissModelSwitchModal(content string, sendKeys func(keys ...string) error, sleep func(time.Duration)) (bool, error) {
	if !runtime.ContainsModelSwitchModal(content) {
		return false, nil
	}
	if err := sendKeys("Down"); err != nil {
		return true, err
	}
	sleep(modelSwitchDismissConfirmDelay)
	return true, sendKeys("Enter")
}

// midSessionDialogSettleDelay lets a just-dismissed mid-session dialog retire
// from the pane before the nudge text is pasted, so the message lands at the
// prompt rather than in a closing overlay.
const midSessionDialogSettleDelay = 500 * time.Millisecond

// dismissMidSessionDialogBeforeNudge clears a blocking mid-session dialog (the
// token-ceiling resume selector, the periodic feedback prompt, or the provider
// session-limit chooser) on target so an imminent nudge lands at the prompt
// instead of being absorbed by the dialog. It reports whether a dialog was
// dismissed so the caller can let the UI settle before delivering text.
//
// Best-effort: a capture (peek) failure or a dismissal send-keys failure is
// swallowed and reported as "no dialog dismissed" so the nudge still proceeds
// to its own retry-wrapped delivery path. NudgeSession previously did not
// depend on CapturePane for delivery; gating it on this pre-step would regress
// load-bearing nudges (health-patrol restarts, mail, sling work delivery) on a
// transient capture-pane error even though the message could still be
// delivered. Mirrors DismissModelSwitchModalIfPresent, which swallows the
// identical errors.
//
// target is the nudge's resolved agent pane (agentInputTarget).
func (t *Tmux) dismissMidSessionDialogBeforeNudge(ctx context.Context, target string) bool {
	dismissed, err := t.dismissMidSessionDialogOn(ctx, target)
	if err != nil {
		return false
	}
	return dismissed
}

// dismissMidSessionDialogOn peeks target's visible screen once and, when a
// known mid-session dialog is its active bottom block, sends that dialog's
// keys (runtime.DismissMidSessionDialogs).
// A canceled fenced caller sends nothing; an unfenced one ignores
// cancellation (inputCtx). Once keys start, the sequence completes despite a
// cancellation, so no stray "1" is left without its Enter, unless the fence
// misses or tmux fails: the keys keep ctx's pane guard but not its
// cancellation. The caller holds the session's nudge lock.
func (t *Tmux) dismissMidSessionDialogOn(ctx context.Context, target string) (bool, error) {
	ctx = inputCtx(ctx)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	keysCtx := context.WithoutCancel(ctx)
	return runtime.DismissMidSessionDialogs(
		context.Background(),
		func() (string, error) { return t.CaptureVisiblePane(target) },
		func(keys ...string) error {
			for _, k := range keys {
				if _, err := t.runCtx(keysCtx, "send-keys", "-t", paneTarget(target), k); err != nil {
					return err
				}
			}
			return nil
		},
	)
}

// dismissMidSessionDialogBeforeIdleWait takes nudgeSession's step 0 ahead of
// Provider.nudge's idle wait. A blocking mid-session dialog does not close by
// itself, and the session-limit chooser, a numbered menu, never reads idle
// (isMenuCursorRow), so a nudge that waited first would run out its whole
// window before step 0 cleared the dialog. Best-effort, as step 0 is: a failed
// look, a lock timeout or an unresolved pane skips it
// (dismissMidSessionDialogLocked).
func (t *Tmux) dismissMidSessionDialogBeforeIdleWait(ctx context.Context, session string) {
	_, _ = t.dismissMidSessionDialogLocked(ctx, session)
}

// midSessionDialogShowing reports whether a known blocking mid-session dialog
// is the active bottom block of session's agent pane, by one look at its
// visible screen. It sends nothing and takes no lock.
func (t *Tmux) midSessionDialogShowing(session string) (bool, error) {
	target, err := t.agentInputTarget(session)
	if err != nil {
		return false, err
	}
	screen, err := t.CaptureVisiblePane(target)
	if err != nil {
		return false, err
	}
	return runtime.MidSessionDialogShowing(screen), nil
}

// dismissMidSessionDialogLocked clears a blocking mid-session dialog on
// session's agent pane under the session's nudge lock, for a caller that is
// not already delivering a nudge. Its first look takes no lock: with no
// dialog on screen there is nothing to clear, and a nudge's idle wait must not
// queue behind another nudge's delivery, since each wait is judged on the
// record as it decides. A dialog on screen takes the nudge lock, held through
// the settle delay, and the dismissal peeks again under it, so a concurrent
// nudge finds the dialog gone and never types its own dismissal keys into the
// prompt. It reports whether it sent a dialog's keys; an error is a failed
// pane resolution, look, lock or send.
func (t *Tmux) dismissMidSessionDialogLocked(ctx context.Context, session string) (bool, error) {
	if showing, err := t.midSessionDialogShowing(session); err != nil || !showing {
		return false, err
	}
	target, err := t.agentInputTarget(session)
	if err != nil {
		return false, err
	}
	if !acquireNudgeLock(session, t.limits().NudgeLockTimeout) {
		return false, fmt.Errorf("nudge lock timeout for session %q: previous nudge may be hung", session)
	}
	defer releaseNudgeLock(session)
	dismissed, err := t.dismissMidSessionDialogOn(ctx, target)
	if err != nil {
		return false, err
	}
	if dismissed {
		time.Sleep(midSessionDialogSettleDelay)
	}
	return dismissed, nil
}

// DismissModelSwitchModalIfPresent clears a mid-session Codex/GPT model-switch
// modal on the session's agent pane (keeping the current model — no downgrade,
// no spend change) so a session that would otherwise hang on it can proceed.
// No-op when the modal is absent. Best-effort: capture/send failures are
// swallowed (the caller retries on the next wake). The resume, feedback, and
// session-limit mid-session dialogs are handled separately by
// runtime.DismissMidSessionDialogs (see midSessionDialogs) via
// dismissMidSessionDialogBeforeNudge.
func (t *Tmux) DismissModelSwitchModalIfPresent(session string) {
	t.dismissModelSwitchModalIfPresentCtx(context.Background(), session)
}

// dismissModelSwitchModalIfPresentCtx is DismissModelSwitchModalIfPresent
// under ctx (and a fenced operation's guard).
func (t *Tmux) dismissModelSwitchModalIfPresentCtx(ctx context.Context, session string) {
	target, err := t.agentInputTarget(session)
	if err != nil {
		return
	}
	content, err := t.CapturePane(target, promptObservationLines)
	if err != nil {
		return
	}
	_, _ = dismissModelSwitchModal(content,
		func(keys ...string) error {
			for _, k := range keys {
				if _, err := t.runCtx(ctx, "send-keys", "-t", paneTarget(target), k); err != nil {
					return err
				}
			}
			return nil
		},
		time.Sleep,
	)
}

const (
	feedbackSurveyMountGuard        = 600 * time.Millisecond
	feedbackSurveyDigitPollInterval = 100 * time.Millisecond
	feedbackSurveyDigitDeadline     = time.Second
)

var errFeedbackSurveyDigitUnresolved = errors.New("feedback survey dismiss digit sent but the composer was left unreadable or holding other input")

func dismissFeedbackSurveyModal(capture func() (string, error), attached func() bool, sendKeys func(keys ...string) error, sleep func(time.Duration)) error {
	if attached() {
		return nil
	}
	sleep(feedbackSurveyMountGuard)
	content, err := capture()
	if err != nil || !runtime.ContainsFeedbackSurveyModal(content) {
		return nil
	}
	if composer, observed := feedbackSurveyComposer(content); !observed || composer != "" {
		return nil
	}
	if attached() {
		return nil
	}
	if err := sendKeys("0"); err != nil {
		return err
	}
	composer, surveyGone, err := awaitFeedbackSurveyDigit(capture, sleep)
	switch {
	case err != nil:
		return err
	case composer == "0", composer == "" && !surveyGone:
		if attached() {
			return errFeedbackSurveyDigitUnresolved
		}
		return sendKeys("C-u")
	case composer != "":
		return errFeedbackSurveyDigitUnresolved
	}
	return nil
}

func awaitFeedbackSurveyDigit(capture func() (string, error), sleep func(time.Duration)) (string, bool, error) {
	var composer string
	var observed, surveyGone bool
	for waited := time.Duration(0); waited < feedbackSurveyDigitDeadline; waited += feedbackSurveyDigitPollInterval {
		sleep(feedbackSurveyDigitPollInterval)
		content, err := capture()
		if err != nil {
			return "", false, err
		}
		composer, observed = feedbackSurveyComposer(content)
		surveyGone = !runtime.ContainsFeedbackSurveyModal(content)
		if observed && surveyGone {
			break
		}
	}
	if !observed {
		return "", false, errFeedbackSurveyDigitUnresolved
	}
	return composer, surveyGone, nil
}

func feedbackSurveyComposer(content string) (string, bool) {
	lines := strings.Split(content, "\n")
	remainder, observed := lastComposerRemainder(lines, DefaultReadyPromptPrefix)
	if !observed {
		return "", false
	}
	rows := []string{strings.TrimSpace(strings.TrimRight(strings.TrimSpace(remainder), "│┃"))}
	promptRow := -1
	for i, line := range lines {
		if matchesPromptPrefix(line, DefaultReadyPromptPrefix) {
			promptRow = i
		}
	}
	for _, line := range lines[promptRow+1:] {
		trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\u00a0", " "))
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "│") && !strings.HasPrefix(trimmed, "┃") {
			break
		}
		rows = append(rows, strings.TrimSpace(strings.Trim(trimmed, "│┃")))
	}
	return strings.TrimSpace(strings.Join(rows, "\n")), true
}

// DismissFeedbackSurveyModalIfPresent clears Claude Code's post-turn
// feedback survey (ga-zg7fjq) on the session's agent pane so a pending nudge
// is not corrupted by, or silently swallowed into, the survey's
// single-digit input handler. No-op when the survey is absent. It stops
// keying as soon as a client is attached or attachment cannot be determined,
// checked before each keystroke, since the dismiss digit and its cleanup
// would land in a human's composer. A parked survey
// reads idle to WaitForIdle, so callers must not gate this on an idle-wait
// failure branch -- see the unconditional call from NudgeSession. When the
// survey is present it blocks for the survey's mount window plus up to a
// second while the dismiss digit is consumed. Failures to read the pane
// before the digit is typed are swallowed, since nothing has been keyed and
// the nudge can still be delivered. A returned error means the digit was
// typed and its fate could not be confirmed, so the caller must not paste on
// top of it.
func (t *Tmux) DismissFeedbackSurveyModalIfPresent(session string) error {
	// Nothing is keyed when the lookup fails, so the nudge can still go on.
	target, err := t.agentInputTarget(session)
	if err != nil {
		return nil
	}
	return t.dismissFeedbackSurveyModalIn(context.Background(), session, target)
}

// dismissFeedbackSurveyModalIn is DismissFeedbackSurveyModalIfPresent for
// session's already-resolved agent pane target.
func (t *Tmux) dismissFeedbackSurveyModalIn(ctx context.Context, session, target string) error {
	sendKeys := func(keys ...string) error {
		for _, k := range keys {
			if _, err := t.runCtx(ctx, "send-keys", "-t", paneTarget(target), k); err != nil {
				return err
			}
		}
		return nil
	}

	capture := func() (string, error) {
		return t.CaptureVisiblePane(target)
	}
	attached := func() bool {
		attached, err := t.SessionAttachedWithError(session)
		return err != nil || attached
	}
	content, err := capture()
	if err != nil || !runtime.ContainsFeedbackSurveyModal(content) {
		return nil
	}
	return dismissFeedbackSurveyModal(capture, attached, sendKeys, time.Sleep)
}

// GetPaneCommand returns the current command running in a pane.
// Returns "bash", "zsh", "claude", "node", etc.
func (t *Tmux) GetPaneCommand(session string) (string, error) {
	// The agent pane, never the active one (see readAgentPane).
	out, err := t.readAgentPane(t.run, session, "#{pane_current_command}")
	if err != nil {
		return "", err
	}
	result := strings.TrimSpace(out)
	if result == "" {
		return "", fmt.Errorf("empty command for session %s (session may not exist)", session)
	}
	return result, nil
}

// agentInputTarget is agentPaneTarget for the input paths that used to go
// through process detection (nudge, input clear, modal dismissal, busy
// probes), fenced to the pane's session and window. A marked session resolves
// exactly as every agent-pane read does (pickAgentPaneRow): its agent pane,
// else errAgentPaneGone, and two agent panes are errAgentPaneAmbiguous, so a
// nudge never lands in a human pane, even one running the same CLI. Only an
// unmarked (pre-upgrade) session falls back to process detection:
// pane_current_command, then process tree inspection (same logic as
// IsRuntimeRunning) for agents started via shell wrappers, then the first
// pane. One list-panes call, plus a show-environment for process names in
// unmarked multi-pane sessions only. Pane ids and explicit targets pass
// through. Every row ends in runtimeInventoryEnd so the executor's trim cannot
// eat the empty #{pane_pid} that tmux 3.8 prints for a dead pane kept by
// remain-on-exit; a row without the terminator is truncated and rejected.
func (t *Tmux) agentInputTarget(session string) (string, error) {
	if !validSessionNameRe.MatchString(session) {
		return session, nil
	}
	// List all panes across all windows (-s). Without -s, list-panes only
	// shows the active window's panes, missing agent panes in other windows.
	out, err := t.run("list-panes", "-s", "-t", paneTarget(session), "-F",
		agentPaneMarkerFormat+"\t#{window_id}.#{pane_id}\t#{pane_current_command}\t#{pane_pid}\t"+runtimeInventoryEnd)
	if err != nil {
		return "", err
	}
	fields, err := pickAgentPaneRow(out)
	if err != nil {
		return "", fmt.Errorf("session %s: %w", session, err)
	}
	type row struct{ target, cmd, pid string }
	parse := func(fields string) (row, bool) {
		parts := strings.SplitN(fields, "\t", 4)
		if len(parts) < 4 || parts[3] != runtimeInventoryEnd ||
			!strings.HasPrefix(parts[0], "@") || !strings.Contains(parts[0], ".%") {
			return row{}, false
		}
		return row{target: paneTarget(session) + parts[0], cmd: parts[1], pid: parts[2]}, true
	}
	first, ok := parse(fields)
	if !ok {
		return "", fmt.Errorf("no panes found in session %s (got %q)", session, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	unmarked := !slices.ContainsFunc(lines, func(line string) bool {
		mark, _, _ := strings.Cut(line, "\t")
		return mark != "pane"
	})
	if !unmarked || len(lines) == 1 {
		// The marked agent pane, or an unmarked session's only pane.
		return first.target, nil
	}

	// Get agent process names from session environment
	names := proctable.ProcessNameSet(t.resolveSessionProcessNames(session))
	if len(names) == 0 {
		return first.target, nil
	}
	// Each pane is judged as IsRuntimeRunning judges it: a direct
	// pane_current_command match, the pane process itself
	// (version-as-argv[0], e.g. "2.1.30"), then its descendants (agents
	// under shells or wrapper roots such as systemd-run or the gc-osc7501
	// relay, which stay pane_current_command). A pane without a direct match
	// is judged by its own subtree; where that read fails, by one
	// process-table snapshot, taken at the first such pane and serving every
	// pane after it, so a direct match reads no process table. Without
	// either (a failed read leaves the snapshot empty) only a direct match
	// can pick a pane.
	var (
		full     processSnapshot
		fullRead bool
	)
	for _, line := range lines {
		_, fields, _ := strings.Cut(line, "\t")
		r, ok := parse(fields)
		if !ok {
			continue
		}
		if _, direct := names[r.cmd]; direct {
			return r.target, nil
		}
		processes, err := t.paneSubtree(r.pid)
		if err != nil {
			if !fullRead {
				full, _ = t.readProcessSnapshot()
				fullRead = true
			}
			processes = full
		}
		if (paneRuntimeState{Command: r.cmd, PID: r.pid}).processAlive(names, processes) {
			return r.target, nil
		}
	}

	// No agent pane found: the first pane, as for every other agent-pane read.
	return first.target, nil
}

// The agent-pane marker and its classifier are shared with the ssh provider
// (see [runtime.TmuxAgentPaneOption]); these names keep this file readable.
const (
	agentPaneOption       = runtime.TmuxAgentPaneOption
	agentSessionOption    = runtime.TmuxAgentSessionOption
	agentPaneMarkerFormat = runtime.TmuxAgentPaneMarkerFormat
	agentPaneMarked       = runtime.TmuxAgentPaneMarked
)

var (
	errAgentPaneGone      = runtime.ErrTmuxAgentPaneGone
	errAgentPaneAmbiguous = runtime.ErrTmuxAgentPaneAmbiguous
)

// agentPaneWarningOut receives agent-pane marking warnings (a var so tests
// can capture it).
var agentPaneWarningOut io.Writer = os.Stderr

// markAgentPane marks pane (the id new-session printed, else the session's
// only pane) as session's agent pane, then flags the session as marked. The
// flag follows a successful mark only: a flagged session with no marked pane
// fails closed. A failure is logged and otherwise tolerated: an unmarked
// session falls back to its first pane, exactly as one created before the
// marker existed, and respawnAgent retries the mark.
func (t *Tmux) markAgentPane(session, pane string) {
	target := strings.TrimSpace(pane)
	if !wellFormedTmuxID(target, '%') {
		target = paneTarget(session)
	}
	if _, err := t.run("set-option", "-p", "-F", "-t", target, agentPaneOption, "#{session_id}"); err != nil {
		_, _ = fmt.Fprintf(agentPaneWarningOut, "warning: session %q: marking agent pane %s: %v\n", session, target, err)
		return
	}
	// set-option's -t is a target-pane: only "=name:" names the session
	// exactly ("=name" is refused).
	if _, err := t.run("set-option", "-t", paneTarget(session), agentSessionOption, "1"); err != nil {
		_, _ = fmt.Fprintf(agentPaneWarningOut, "warning: session %q: flagging marked session: %v\n", session, err)
	}
}

// adoptAgentPane marks an unmarked session (one created before the marker,
// or whose create-time mark failed) when it has exactly one pane, which can
// only be the agent's. Best-effort; anything else is left as it is.
func (t *Tmux) adoptAgentPane(session string) {
	out, err := t.run("list-panes", "-s", "-t", paneTarget(session), "-F", agentPaneMarkerFormat+"\t#{pane_id}")
	if err != nil {
		return
	}
	rows := strings.Split(strings.TrimSpace(out), "\n")
	if len(rows) != 1 {
		return
	}
	if mark, pane, _ := strings.Cut(rows[0], "\t"); mark == "pane" {
		t.markAgentPane(session, pane)
	}
}

// readAgentPane expands format for target's agent pane. A pane id or other
// explicit target is read directly. A session name is resolved in one
// list-panes call over all its windows (see pickAgentPaneRow): its marked
// agent pane, else (a session created before the marker) the first pane of
// the first window, which list-panes lists first whatever base-index and
// pane-base-index are.
//
// Never the active pane, and never ":^.0": under pane-base-index 1 there is
// no pane index 0, and display-message silently answers for the window's
// active pane, which may be a human's split.
func (t *Tmux) readAgentPane(run func(...string) (string, error), target, format string) (string, error) {
	if !validSessionNameRe.MatchString(target) {
		return run("display-message", "-t", target, "-p", format)
	}
	out, err := run("list-panes", "-s", "-t", paneTarget(target), "-F", agentPaneMarkerFormat+"\t"+format)
	if err != nil {
		return "", err
	}
	fields, err := pickAgentPaneRow(out)
	if err != nil {
		return "", fmt.Errorf("session %s: %w", target, err)
	}
	return fields, nil
}

// readAgentPaneCtx is readAgentPane under ctx.
func (t *Tmux) readAgentPaneCtx(ctx context.Context, target, format string) (string, error) {
	return t.readAgentPane(func(args ...string) (string, error) { return t.runCtxRaw(ctx, args...) }, target, format)
}

// pickAgentPaneRow is [runtime.PickTmuxAgentPaneRow].
func pickAgentPaneRow(out string) (string, error) { return runtime.PickTmuxAgentPaneRow(out) }

// agentPaneTarget returns a tmux target for a session's agent pane, fenced to
// the session and window it was found in ("=name:@W.%P"): pane ids are
// server-global and restart at %0 with a new server, so a bare stale id could
// name another session's pane, while a fenced one fails ("can't find pane" or
// "can't find window"). Pane ids and explicit targets pass through unchanged.
// A failed lookup is returned, never answered with the session's active pane.
func (t *Tmux) agentPaneTarget(target string) (string, error) {
	if !validSessionNameRe.MatchString(target) {
		return target, nil
	}
	out, err := t.readAgentPane(t.run, target, "#{window_id}.#{pane_id}")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(out, "@") || !strings.Contains(out, ".%") {
		return "", fmt.Errorf("no panes found in session %s (got %q)", target, out)
	}
	return paneTarget(target) + strings.TrimSpace(out), nil
}

// GetPaneWorkDir returns the current working directory of a session's agent
// pane (see readAgentPane), or of a pane id.
func (t *Tmux) GetPaneWorkDir(session string) (string, error) {
	out, err := t.readAgentPane(t.run, session, "#{pane_current_path}")
	if err != nil {
		return "", err
	}
	result := strings.TrimSpace(out)
	if result == "" {
		return "", fmt.Errorf("empty working directory for session %s (session may not exist)", session)
	}
	return result, nil
}

// GetPanePID returns the PID of the pane's main process. A session name
// reads its agent pane (see readAgentPane); a pane ID (e.g., "%5") is read
// directly.
func (t *Tmux) GetPanePID(target string) (string, error) {
	out, err := t.readAgentPane(t.run, target, "#{pane_pid}")
	if err != nil {
		return "", err
	}
	result := strings.TrimSpace(out)
	if result == "" {
		return "", fmt.Errorf("empty PID for target %s (session may not exist)", target)
	}
	return result, nil
}

func (t *Tmux) paneProcessState(target string) (paneProcessState, error) {
	out, err := t.readAgentPane(t.run, target, "#{pane_pid}\t#{pane_dead}")
	if errors.Is(err, errAgentPaneGone) {
		// No agent pane, no agent process: an empty kill plan, never the
		// process tree of a human pane left in the session.
		return paneProcessState{Dead: true}, nil
	}
	if err != nil {
		return paneProcessState{}, err
	}
	return parsePaneProcessState(out, target)
}

func parsePaneProcessState(output, target string) (paneProcessState, error) {
	if strings.TrimSpace(output) == "" {
		return paneProcessState{}, fmt.Errorf("%w for target %s", errEmptyPaneProcessState, target)
	}
	fields := strings.Fields(output)
	// tmux 3.8 prints an empty #{pane_pid} for a dead pane, so the observation
	// is "\t1" (session targets, after the marker column is cut) or "1" (pane
	// targets, trimmed by the executor): a lone "1" is a dead pane with no PID.
	if len(fields) == 1 && fields[0] == "1" {
		return paneProcessState{Dead: true}, nil
	}
	if len(fields) != 2 {
		return paneProcessState{}, fmt.Errorf("unexpected pane process state %q for target %s", output, target)
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 1 {
		return paneProcessState{}, fmt.Errorf("invalid pane PID %q for target %s", fields[0], target)
	}
	switch fields[1] {
	case "0":
		return paneProcessState{PID: pid}, nil
	case "1":
		return paneProcessState{PID: pid, Dead: true}, nil
	default:
		return paneProcessState{}, fmt.Errorf("unexpected pane_dead value %q for target %s", fields[1], target)
	}
}

func (t *Tmux) capturePaneProcessKillPlan(target string, exclude map[int]bool) (processKillPlan, error) {
	return capturePaneProcessKillPlan(
		func() (paneProcessState, error) { return t.paneProcessState(target) },
		proctable.SnapshotProcesses,
		proctable.ProcessIdentity,
		exclude,
	)
}

// IsPaneDead reports whether the target pane's process has exited while the
// pane remains visible (for example because remain-on-exit is enabled).
// When target is a session name, its agent pane is queried (see readAgentPane).
func (t *Tmux) IsPaneDead(target string) (bool, error) {
	return t.isPaneDead(target, false)
}

func (t *Tmux) isPaneDeadForAttach(target string) (bool, error) {
	return t.isPaneDead(target, true)
}

func (t *Tmux) isPaneDead(target string, noStart bool) (bool, error) {
	run := t.run
	if noStart {
		run = t.runForAttach
	}
	out, err := t.readAgentPane(run, target, "#{pane_dead}")
	if errors.Is(err, errAgentPaneGone) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(out) {
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("unexpected pane_dead value %q for target %s", out, target)
	}
}

// PaneDeadInfo returns the exit status and terminating signal of a dead pane
// (a remain-on-exit corpse) for the target session's agent pane. tmux
// reports these via #{pane_dead_status} (exit code) and #{pane_dead_signal}
// (signal name/number). Both are best-effort: empty strings when the pane is
// not dead or tmux cannot report them, so callers can record whatever is
// available without failing.
func (t *Tmux) PaneDeadInfo(session string) (status, signal string) {
	out, err := t.readAgentPane(t.run, session, "#{pane_dead_status}|#{pane_dead_signal}")
	if err != nil {
		return "", ""
	}
	parts := strings.SplitN(strings.TrimSpace(out), "|", 2)
	status = strings.TrimSpace(parts[0])
	if len(parts) == 2 {
		signal = strings.TrimSpace(parts[1])
	}
	return status, signal
}

func (t *Tmux) sessionPanesDead(session string) (bool, error) {
	out, err := t.run("list-panes", "-s", "-t", paneTarget(session), "-F", "#{pane_dead}")
	if err != nil {
		return false, err
	}
	values := strings.Fields(out)
	if len(values) == 0 {
		return false, fmt.Errorf("empty pane_dead list for session %s", session)
	}
	for _, value := range values {
		switch value {
		case "0":
			return false, nil
		case "1":
			continue
		default:
			return false, fmt.Errorf("unexpected pane_dead value %q for session %s", value, session)
		}
	}
	return true, nil
}

// IsSessionRunning reports whether the tmux session exists and its primary pane
// still has a live process. Dead panes kept by remain-on-exit are treated as
// not running.
func (t *Tmux) IsSessionRunning(session string) bool {
	has, err := t.HasSession(session)
	if err != nil || !has {
		return false
	}
	dead, err := t.IsPaneDead(session)
	if err != nil {
		// Fall back to session existence on query failures to avoid false
		// negatives when tmux cannot report pane state.
		return true
	}
	return !dead
}

// GetSessionActivity returns the last genuine agent activity time for a session.
//
// It is built on tmux per-window activity (rawSessionActivity) but discounts
// activity that is only gc's own send-keys echo. gc wakes/nudges agents by
// sending keystrokes into the pane, which advances #{window_activity} even when
// the agent never runs a turn (the park-on-wake loop). Without discounting, a
// woken-but-unresponsive agent looks perpetually active, misleading last_active
// and the idle / auto-suspend / reconciler logic keyed off it. See
// discountPokeActivity. This is LLM-agnostic: purely gc input vs pane output, so
// it holds for Claude Code, Codex, or any agent CLI running in the pane.
func (t *Tmux) GetSessionActivity(session string) (time.Time, error) {
	wa, err := t.rawSessionActivity(session)
	if err != nil {
		return time.Time{}, err
	}
	return t.discountedActivity(session, wa), nil
}

// discountedActivity applies the poke discount to an already-read raw window
// activity. Callers that obtained wa from a batched fleet snapshot instead of a
// per-session read get the same answer GetSessionActivity would give, so
// batching cannot silently drop the discount and make every parked agent look
// freshly active.
func (t *Tmux) discountedActivity(session string, wa time.Time) time.Time {
	t.pokeMu.Lock()
	pk, ok := t.pokes[session]
	t.pokeMu.Unlock()
	if !ok {
		return wa
	}
	return discountPokeActivity(wa, pk, time.Now())
}

// rawSessionActivity returns the most recent tmux per-window activity timestamp.
//
// For detached agent sessions, tmux's #{session_activity} does not advance on
// pane I/O — it effectively sticks to creation/attach time. Query per-window
// activity instead and take the most recent timestamp so detached output and
// send-keys both count.
func (t *Tmux) rawSessionActivity(session string) (time.Time, error) {
	out, err := t.run("list-windows", "-t", session, "-F", "#{window_activity}")
	if err != nil {
		return time.Time{}, err
	}

	timestamp, err := runtime.LatestTmuxWindowActivity(out)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(timestamp, 0), nil
}

// recordPoke snapshots the genuine session activity and timestamps a
// gc-initiated send-keys ("poke", e.g. a wake/nudge), so a later
// GetSessionActivity can discount the poke's own keystroke echo.
func (t *Tmux) recordPoke(session string) {
	prior, err := t.GetSessionActivity(session)
	if err != nil {
		prior = time.Time{}
	}
	t.recordPokeAt(session, prior, time.Now())
}

// recordPokeAt stamps a poke with an explicit prior activity and timestamp,
// for callers (NudgeSession/NudgePane) whose send spans longer than pokeEcho:
// they capture prior BEFORE the first keystroke and stamp `at` AFTER the last,
// so the echo window brackets the final keystroke regardless of delivery load.
func (t *Tmux) recordPokeAt(session string, prior, at time.Time) {
	t.pokeMu.Lock()
	if t.pokes == nil {
		t.pokes = make(map[string]pokeInfo)
	}
	t.pokes[session] = pokeInfo{at: at, prior: prior}
	t.pokeMu.Unlock()
}

// beginPoke snapshots the genuine pre-nudge activity for session (via pokePrior,
// which also carries a still-unanswered earlier poke's baseline forward) and
// returns a commit closure. Callers invoke commit only after the nudge's final
// keystroke is confirmed delivered; it stamps the poke so a later
// GetSessionActivity discounts gc's own keystroke echo (see discountPokeActivity)
// instead of counting the nudge as the agent responding. A nudge that never
// confirms delivery must not call commit, leaving last_active untouched. This is
// the shared prior-before-write / stamp-after-delivery contract used by
// NudgeSession, NudgePane, and the hidden-attached send path.
func (t *Tmux) beginPoke(session string) (commit func()) {
	prior := t.pokePrior(session)
	return func() { t.recordPokeAt(session, prior, time.Now()) }
}

// pokePrior snapshots the genuine session activity to record as a new poke's
// prior. It reads raw window activity but, when an earlier unanswered poke is
// still on record, carries that poke's prior forward (see pokePriorBaseline) so
// chained gc nudges inside pokeGrace don't ratchet last_active up to gc's own
// earlier keystroke echo. Returns the zero time when raw activity cannot be
// read, matching GetSessionActivity's degradation (discountPokeActivity then
// declines to discount a zero prior).
func (t *Tmux) pokePrior(session string) time.Time {
	raw, err := t.rawSessionActivity(session)
	if err != nil {
		return time.Time{}
	}
	t.pokeMu.Lock()
	pk, ok := t.pokes[session]
	t.pokeMu.Unlock()
	return pokePriorBaseline(raw, pk, ok)
}

// discountPokeActivity resolves the genuine activity time from the raw tmux
// window activity (wa), the last recorded gc poke (pk) and the current time:
// the discount shared with the providers that drive tmux in a box
// ([runtime.DiscountPokeActivity]).
func discountPokeActivity(wa time.Time, pk pokeInfo, now time.Time) time.Time {
	return runtime.DiscountPokeActivity(wa, pk.poke(), now)
}

// pokePriorBaseline selects the genuine activity to record as a new poke's
// prior, carrying an unanswered earlier poke's baseline forward
// ([runtime.PokePriorBaseline]).
func pokePriorBaseline(raw time.Time, pk pokeInfo, hasPoke bool) time.Time {
	return runtime.PokePriorBaseline(raw, pk.poke(), hasPoke)
}

// ZombieStatus describes the liveness state of a tmux agent session.
type ZombieStatus int

const (
	// SessionHealthy means the session exists and the agent process is alive.
	SessionHealthy ZombieStatus = iota
	// SessionDead means the tmux session does not exist.
	SessionDead
	// AgentDead means the tmux session exists but the agent process has died.
	AgentDead
	// AgentHung means the tmux session and agent process exist but there has
	// been no tmux activity for longer than the specified threshold.
	AgentHung
)

// String returns a human-readable label for the zombie status.
func (z ZombieStatus) String() string {
	switch z {
	case SessionHealthy:
		return "healthy"
	case SessionDead:
		return "session-dead"
	case AgentDead:
		return "agent-dead"
	case AgentHung:
		return "agent-hung"
	default:
		return "unknown"
	}
}

// IsZombie returns true if the status represents a zombie (any non-healthy state
// where the session exists but the agent is dead or hung).
func (z ZombieStatus) IsZombie() bool {
	return z == AgentDead || z == AgentHung
}

// CheckSessionHealth determines the health status of an agent session.
// It performs three levels of checking:
//  1. Session existence (tmux has-session)
//  2. Agent process liveness (IsAgentAlive — checks process tree)
//  3. Activity staleness (GetSessionActivity — checks tmux output timestamp)
//
// The maxInactivity parameter controls how long a session can be idle before
// being considered hung. Pass 0 to skip activity checking (only check process
// liveness). A reasonable default for production is 10-15 minutes.
//
// This is the preferred unified method for zombie detection across all agent types.
func (t *Tmux) CheckSessionHealth(session string, maxInactivity time.Duration) ZombieStatus {
	// Level 1: Does the tmux session exist?
	alive, err := t.HasSession(session)
	if err != nil || !alive {
		return SessionDead
	}

	// Level 2: Is the agent process running inside the session?
	if !t.IsAgentAlive(session) {
		return AgentDead
	}

	// Level 3: Has there been recent activity? (optional)
	if maxInactivity > 0 {
		lastActivity, err := t.GetSessionActivity(session)
		if err == nil && !lastActivity.IsZero() {
			if time.Since(lastActivity) > maxInactivity {
				return AgentHung
			}
		}
		// On error or zero time, skip activity check — don't false-positive
	}

	return SessionHealthy
}

// readProcessSnapshot takes one process-table snapshot under the state
// cache's fetch bound. procps reads the whole process table for every ps or
// pgrep it runs, so a one-shot pane probe that cannot read the pane's own
// subtree (readPaneProcesses) judges the whole process tree against a single
// snapshot walked in memory rather than forking a ps per descendant: under a
// wrapper root (the gc-osc7501 relay -> sudo -> bwrap -> claude) that walk
// cost 17 full reads per look, seconds on a busy host.
//
// The bound can fail a read the per-process walk would have finished: under
// fleet load the full-OS scan runs past fetchTimeout. A failure is logged,
// rate-limited (processSnapshotFailureLog).
func (t *Tmux) readProcessSnapshot() (processSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	processes, err := fetchProcessSnapshot(ctx)
	if err != nil {
		t.snapshotFailures.note("process snapshot failed; until one succeeds, pane probes cannot verify an agent that is not its pane's own command", err)
	}
	return processes, err
}

// processSnapshotFailureLogEvery bounds a processSnapshotFailureLog to one
// line per interval: a start's command wait looks every pollInterval, and on
// a saturated host every look fails.
const processSnapshotFailureLogEvery = time.Minute

// processSnapshotFailureLog rate-limits the failure log of one process read
// the pane probes take: the full snapshot (readProcessSnapshot) or the pane's
// subtree (paneSubtree).
type processSnapshotFailureLog struct {
	mu         sync.Mutex
	at         time.Time // last failure logged
	suppressed int       // failures since at, not logged
	// logf writes the log line. Nil selects log.Printf.
	logf func(format string, args ...any)
}

// note logs a failed read, what saying which and what it costs, at most once
// per processSnapshotFailureLogEvery, counting the failures it skips toward
// the next line.
func (l *processSnapshotFailureLog) note(what string, err error) {
	l.mu.Lock()
	now, since, suppressed := time.Now(), l.at, l.suppressed
	if !since.IsZero() && now.Sub(since) < processSnapshotFailureLogEvery {
		l.suppressed++
		l.mu.Unlock()
		return
	}
	l.at, l.suppressed = now, 0
	logf := l.logf
	l.mu.Unlock()

	if logf == nil {
		logf = log.Printf
	}
	var unlogged string
	if suppressed > 0 {
		unlogged = fmt.Sprintf(" (%d more failures since %s)", suppressed, since.Format(time.RFC3339))
	}
	logf("tmux: %s: %v%s", what, err, unlogged)
}

// FindSessionByWorkDir finds tmux sessions where the pane's current working directory
// matches or is under the target directory. Returns session names that match.
// If processNames is provided, only returns sessions that match those processes.
// If processNames is nil or empty, returns all sessions matching the directory.
func (t *Tmux) FindSessionByWorkDir(targetDir string, processNames []string) ([]string, error) {
	sessions, err := t.ListSessions()
	if err != nil {
		return nil, err
	}

	var matches []string
	for _, session := range sessions {
		if session == "" {
			continue
		}

		workDir, err := t.GetPaneWorkDir(session)
		if err != nil {
			continue // Skip sessions we can't query
		}

		// Check if workdir matches target (exact match or subdir)
		if workDir == targetDir || strings.HasPrefix(workDir, targetDir+"/") {
			if len(processNames) > 0 {
				if t.IsRuntimeRunning(session, processNames) {
					matches = append(matches, session)
				}
				continue
			}
			matches = append(matches, session)
		}
	}

	return matches, nil
}

// CapturePane captures the visible screen plus the last `lines` rows of
// scrollback history of a pane. A session name captures its agent pane
// (agentPaneTarget), as do the other CapturePane variants; a polling caller
// resolves the pane once and passes the resolved target, which is used as is.
func (t *Tmux) CapturePane(session string, lines int) (string, error) {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return "", err
	}
	return t.run("capture-pane", "-p", "-t", target, "-S", fmt.Sprintf("-%d", lines))
}

// CaptureVisiblePane captures only the current visible screen of a pane, with
// no scrollback history (no "-S"). The mid-session dialog dismissal
// (dismissMidSessionDialogBeforeNudge) uses this instead of CapturePane so an
// already-dismissed dialog sitting in scrollback cannot satisfy the
// contains-based matchers and inject dismissal keys into a live prompt before
// the intended nudge. A live blocking dialog occupies the visible footer, so
// the visible screen is the correct and sufficient window for that check.
func (t *Tmux) CaptureVisiblePane(session string) (string, error) {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return "", err
	}
	return t.run("capture-pane", "-p", "-t", target)
}

// CapturePaneJoined captures the visible content of a pane with wrapped lines
// rejoined (-J).
//
// [Tmux.CapturePane] returns the pane as displayed, which means tmux has
// inserted a newline at every point a line reached the pane width. A value
// wider than the pane therefore arrives split, and substring matching over it —
// redaction, prompt detection — cannot see it whole. Callers that scan captured
// text for a known string want this variant; callers that reason about the
// visible layout want the plain one.
func (t *Tmux) CapturePaneJoined(session string, lines int) (string, error) {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return "", err
	}
	return t.run("capture-pane", "-p", "-J", "-t", target, "-S", fmt.Sprintf("-%d", lines))
}

// CapturePaneAll captures all scrollback history.
func (t *Tmux) CapturePaneAll(session string) (string, error) {
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return "", err
	}
	return t.run("capture-pane", "-p", "-t", target, "-S", "-")
}

// CapturePaneLines captures the last N lines of a pane as a slice.
func (t *Tmux) CapturePaneLines(session string, lines int) ([]string, error) {
	out, err := t.CapturePane(session, lines)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// AttachSession attaches to an existing session.
// Note: This replaces the current process with tmux attach.
func (t *Tmux) AttachSession(session string) error {
	witness, err := t.captureAttachSocketWitness()
	if err != nil {
		return err
	}
	if err := t.verifyAttachSocketWitness(witness); err != nil {
		return err
	}
	_, err = t.runForAttachWitness(witness, "attach-session", "-t", session)
	return err
}

// SelectWindow selects a window by index.
func (t *Tmux) SelectWindow(session string, index int) error {
	_, err := t.run("select-window", "-t", fmt.Sprintf("%s:%d", session, index))
	return err
}

// SetEnvironment sets an environment variable in the session.
//
// A value that is not argv-safe (see [runtime.ArgvSafeEnvKey]) is set through
// a private command file rather than as a `set-environment` argument, for the
// same reason new-session stages its secret env: tmux client argv is
// world-readable via /proc/<pid>/cmdline. The resulting session environment is
// identical either way.
func (t *Tmux) SetEnvironment(session, key, value string) error {
	args := []string{"set-environment", "-t", sessionTarget(session), key, value}
	if !runtime.ArgvSecretEnvValue(key, value) {
		_, err := t.run(args...)
		return err
	}
	return t.runFromCommandFile(args)
}

// RemoveEnvironment removes an environment variable from the session.
func (t *Tmux) RemoveEnvironment(session, key string) error {
	_, err := t.run("set-environment", "-t", sessionTarget(session), "-u", key)
	return err
}

// errEnvUnset reports that the session answered but does not have the key:
// tmux says "unknown variable" for a key it never had and prints "-KEY" for
// one marked for removal.
var errEnvUnset = errors.New("environment variable not set")

// GetEnvironment gets an environment variable from the session. A key the
// session does not have is an error wrapping errEnvUnset.
func (t *Tmux) GetEnvironment(session, key string) (string, error) {
	out, err := t.run("show-environment", "-t", sessionTarget(session), key)
	if err != nil {
		if strings.Contains(err.Error(), "unknown variable") {
			return "", fmt.Errorf("%w: %s", errEnvUnset, key)
		}
		return "", err
	}
	if out == "-"+key {
		return "", fmt.Errorf("%w: %s", errEnvUnset, key)
	}
	// Output format: KEY=value
	parts := strings.SplitN(out, "=", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("unexpected environment format for %s: %q", key, out)
	}
	return parts[1], nil
}

// GetAllEnvironment returns all environment variables for a session.
func (t *Tmux) GetAllEnvironment(session string) (map[string]string, error) {
	return t.getAllEnvironmentCtx(context.Background(), session)
}

// getAllEnvironmentCtx is GetAllEnvironment under ctx.
func (t *Tmux) getAllEnvironmentCtx(ctx context.Context, session string) (map[string]string, error) {
	out, err := t.runCtxRaw(ctx, "show-environment", "-t", sessionTarget(session))
	if err != nil {
		return nil, err
	}

	env := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") {
			// Skip empty lines and unset markers (lines starting with -)
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			env[parts[0]] = parts[1]
		}
	}
	return env, nil
}

// RenameSession renames a session.
func (t *Tmux) RenameSession(oldName, newName string) error {
	if err := validateSessionName(newName); err != nil {
		return err
	}
	_, err := t.run("rename-session", "-t", sessionTarget(oldName), newName)
	return err
}

// SessionInfo contains information about a tmux session.
type SessionInfo struct {
	Name         string
	Windows      int
	Created      string
	Attached     bool
	Activity     string // Last activity time
	LastAttached string // Last time the session was attached
}

// DisplayMessage shows a message in the tmux status line.
// This is non-disruptive - it doesn't interrupt the session's input.
// Duration is specified in milliseconds.
func (t *Tmux) DisplayMessage(session, message string, durationMs int) error {
	// Set display time temporarily, show message, then restore
	// Use -d flag for duration in tmux 2.9+
	_, err := t.run("display-message", "-t", session, "-d", fmt.Sprintf("%d", durationMs), message)
	return err
}

// DisplayMessageDefault shows a message with default duration (5 seconds).
func (t *Tmux) DisplayMessageDefault(session, message string) error {
	return t.DisplayMessage(session, message, t.limits().DisplayMs)
}

// SendNotificationBanner sends a visible notification banner to a tmux session.
// This interrupts the terminal to ensure the notification is seen.
// Uses echo to print a boxed banner with the notification details.
func (t *Tmux) SendNotificationBanner(session, from, subject string) error {
	// Sanitize inputs for shell safety — proper shell single-quote escaping.
	for _, p := range []*string{&from, &subject} {
		*p = strings.ReplaceAll(*p, "\n", " ")
		*p = strings.ReplaceAll(*p, "\r", " ")
		*p = strings.ReplaceAll(*p, "'", `'\''`)
	}

	// Build the banner text
	banner := fmt.Sprintf(`echo '
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
📬 NEW MAIL from %s
Subject: %s
Run: gc mail inbox
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
'`, from, subject)

	return t.SendKeys(session, banner)
}

// IsAgentRunning checks if an agent appears to be running in the session.
//
// If expectedPaneCommands is non-empty, the pane's current command must match one of them.
// If expectedPaneCommands is empty, any non-shell command counts as "agent running".
func (t *Tmux) IsAgentRunning(session string, expectedPaneCommands ...string) bool {
	cmd, err := t.GetPaneCommand(session)
	if err != nil {
		return false
	}

	if len(expectedPaneCommands) > 0 {
		for _, expected := range expectedPaneCommands {
			if expected != "" && cmd == expected {
				return true
			}
		}
		return false
	}

	// Fallback: any non-shell command counts as running.
	for _, shell := range supportedShells {
		if cmd == shell {
			return false
		}
	}
	return cmd != ""
}

// IsRuntimeRunning checks if a runtime appears to be running in the session.
// Checks both pane command and child processes (for agents started via shell).
// This is the unified agent detection method for all agent types.
//
// When the process table cannot be read it reports true, as the state cache's
// processAlive does: the agent is unverified, not dead, and a failed probe
// must never get a live agent reaped. A caller that needs the agent seen, or
// must tell the two apart, uses runtimeRunning.
func (t *Tmux) IsRuntimeRunning(session string, processNames []string) bool {
	running, err := t.runtimeRunning(session, processNames)
	return running || err != nil
}

// runtimeRunning is IsRuntimeRunning reporting a process table it cannot read
// as an error wrapping runtime.ErrRuntimeUnavailable rather than as an answer.
func (t *Tmux) runtimeRunning(session string, processNames []string) (bool, error) {
	if len(processNames) == 0 {
		return false, nil
	}
	cmd, err := t.GetPaneCommand(session)
	if err != nil {
		return false, nil
	}
	// Check direct pane command match
	for _, name := range processNames {
		if cmd == name {
			return true, nil
		}
	}
	// Check for child processes if pane command is a shell or unrecognized.
	// This handles:
	// - Agents started with "bash -c 'export ... && agent ...'"
	// - Claude Code showing version as argv[0] (e.g., "2.1.29")
	pid, err := t.GetPanePID(session)
	if err != nil || pid == "" {
		return false, nil
	}
	// Judge the pane as the state cache does (paneRuntimeState.processAlive):
	// a shell's descendants; otherwise the process itself, then its
	// descendants. They are read from the pane's own subtree, so a failing
	// full snapshot does not blind the probe (readPaneProcesses).
	processes, err := t.readPaneProcesses(pid)
	if err != nil {
		return false, fmt.Errorf("%w: reading the process table: %w", runtime.ErrRuntimeUnavailable, err)
	}
	return paneRuntimeState{Command: cmd, PID: pid}.processAlive(proctable.ProcessNameSet(processNames), processes), nil
}

// IsAgentAlive checks if an agent is running in the session using agent-agnostic detection.
// It reads GT_PROCESS_NAMES from the session environment for accurate process detection,
// falling back to GT_AGENT-based lookup for legacy sessions.
// This is the preferred method for zombie detection across all agent types: an
// agent whose process table cannot be read is alive to it (see IsRuntimeRunning).
func (t *Tmux) IsAgentAlive(session string) bool {
	return t.IsRuntimeRunning(session, t.resolveSessionProcessNames(session))
}

// resolveSessionProcessNames returns the process names to check for a session.
// Prefers GT_PROCESS_NAMES (set at startup, handles custom agents that shadow
// built-in presets). Falls back to GT_AGENT-based lookup for legacy sessions.
func (t *Tmux) resolveSessionProcessNames(session string) []string {
	// Prefer explicit process names set at startup (handles custom agents correctly)
	if names, err := t.GetEnvironment(session, "GT_PROCESS_NAMES"); err == nil && names != "" {
		return strings.Split(names, ",")
	}
	// Fallback: default to Claude's process names for backwards compatibility.
	// In gastown this called config.GetProcessNames which resolved from preset
	// registry. Inlined here to avoid the config dependency.
	return []string{"node", "claude"}
}

// WaitForCommand polls until the pane is NOT running one of the excluded commands.
// Useful for waiting until a shell has started a new process (e.g., claude).
// Returns nil when a non-excluded command is detected, or error on timeout.
//
// Known pane-root wrappers (see wrapperCommands, e.g. systemd-run under
// GC_AGENT_SLICE) are treated as excluded regardless of excludeCommands: a
// wrapped pane reports the wrapper as pane_current_command for the pane's
// whole lifetime, so first sight of the wrapper does not mean the agent
// command has appeared.
//
// Includes an IsAgentAlive fallback: when the pane command stays as a shell
// (e.g., "bash") or a wrapper root, the agent may be running as a descendant
// process (e.g., "bash -c 'exec claude'", or systemd-run's scope child). In
// these cases pane_current_command never changes, but IsAgentAlive detects
// the descendant. Unlike IsAgentAlive, the fallback needs the agent seen: a
// process table it cannot read shows no agent yet, and the next look reads
// it again.
func (t *Tmux) WaitForCommand(ctx context.Context, session string, excludeCommands []string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		cmd, err := t.GetPaneCommand(session)
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pollInterval):
			}
			continue
		}
		// Check if current command is NOT in the exclude list. Wrapper
		// roots count as excluded: they hide the agent command for the
		// pane's lifetime, so they must never satisfy the wait directly.
		excluded := isWrapperCommand(cmd)
		for _, exc := range excludeCommands {
			if cmd == exc {
				excluded = true
				break
			}
		}
		if !excluded {
			return nil
		}
		// Fallback: the pane command is still a shell or a wrapper root;
		// check whether the agent is running as a descendant (handles
		// bash-wrapped agents and systemd-run scope children). An unread
		// process table (logged by readProcessSnapshot) is "not yet".
		if alive, _ := t.runtimeRunning(session, t.resolveSessionProcessNames(session)); alive {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
	return fmt.Errorf("timeout waiting for command (still running excluded command)")
}

// WaitForShellReady polls until the pane is running a shell command.
// Useful for waiting until a process has exited and returned to shell.
func (t *Tmux) WaitForShellReady(session string, timeout time.Duration) error {
	shells := supportedShells
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cmd, err := t.GetPaneCommand(session)
		if err != nil {
			time.Sleep(pollInterval)
			continue
		}
		for _, shell := range shells {
			if cmd == shell {
				return nil
			}
		}
		time.Sleep(pollInterval)
	}
	return fmt.Errorf("timeout waiting for shell")
}

// WaitForRuntimeReady polls until the runtime's prompt indicator appears in the pane.
// Runtime is ready when we see the configured prompt prefix at the start of a line.
//
// IMPORTANT: Bootstrap vs Steady-State Observation
//
// This function uses regex to detect runtime prompts - a ZFC violation.
// ZFC (Zero False Commands) principle: AI should observe AI, not regex.
//
// Bootstrap (acceptable):
//
//	During cold startup when no AI agent is running, the daemon uses this
//	function to get the Deacon online. Regex is acceptable here.
//
// Steady-State (use AI observation instead):
//
//	Once any AI agent is running, observation should be AI-to-AI:
//	- Deacon monitoring polecats → use patrol formula + AI analysis
//	- Deacon restarting → Mayor watches via 'gt peek'
//	- Mayor restarting → Deacon watches via 'gt peek'

// matchesPromptPrefix reports whether a captured pane line matches the
// configured ready-prompt prefix. It normalizes non-breaking spaces
// (U+00A0) to regular spaces before matching, because Claude Code uses
// NBSP after its ❯ prompt character while the default ReadyPromptPrefix
// uses a regular space. See https://github.com/steveyegge/gastown/issues/1387.
func matchesPromptPrefix(line, readyPromptPrefix string) bool {
	_, ok := promptLineRest(line, readyPromptPrefix)
	return ok
}

// promptLineRest is the normalization behind matchesPromptPrefix: ok reports
// whether line matches readyPromptPrefix, and rest is the text after the
// prefix and the spaces separating it ("" for a bare prompt glyph). Dropping
// the separator keeps rest the same whether the prefix carries its trailing
// space ("› ") or not ("›"), as when idle detection reads the prefix back
// from the tmux environment: tmux output arrives trimmed.
func promptLineRest(line, readyPromptPrefix string) (rest string, ok bool) {
	if readyPromptPrefix == "" {
		return "", false
	}
	trimmed := strings.TrimSpace(line)
	// Normalize NBSP (U+00A0) → regular space so that prompt matching
	// works regardless of which whitespace character the agent uses.
	trimmed = strings.ReplaceAll(trimmed, "\u00a0", " ")
	normalizedPrefix := strings.ReplaceAll(readyPromptPrefix, "\u00a0", " ")
	prefix := strings.TrimSpace(normalizedPrefix)
	// Some TUIs (e.g. grok) render the input line inside a box border, so the
	// captured line is "│ ❯ …" rather than "❯ …". Test a border-stripped variant
	// too so the prompt glyph after the border is detected — otherwise readiness
	// and idle detection never match and queued prompt delivery is never released.
	for _, cand := range []string{trimmed, stripLeadingBoxBorder(trimmed)} {
		if rest, ok := strings.CutPrefix(cand, normalizedPrefix); ok {
			return strings.TrimLeft(rest, " "), true
		}
		if prefix != "" && cand == prefix {
			return "", true
		}
	}
	return "", false
}

// paneShowsReadyPrompt reports whether the live composer in lines is a ready
// prompt. The live composer is the LAST line matching promptPrefix (as in
// paneShowsStagedDraft): agents echo past user turns with the same glyph, so
// earlier prompt lines are transcript. The prompt need not be the last
// non-empty line, since TUIs draw a status footer below it. When that line is
// a numbered menu's cursor row (isMenuCursorRow) the pane is waiting for a
// choice, so this reports false, as it does with no prompt line on screen.
func paneShowsReadyPrompt(lines []string, promptPrefix string) bool {
	i := bottomPromptLine(lines, promptPrefix)
	return i >= 0 && !isMenuCursorRow(lines, i, promptPrefix)
}

// bottomPromptLine returns the index of the last line in lines matching
// promptPrefix, or -1 when none does.
func bottomPromptLine(lines []string, promptPrefix string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if matchesPromptPrefix(lines[i], promptPrefix) {
			return i
		}
	}
	return -1
}

// isMenuCursorRow reports whether lines[i], a line matching promptPrefix, is
// the selected row of a numbered option menu ("› 1. Trust and continue"):
// TUIs mark the highlighted option with their prompt glyph, so the row matches
// the ready prefix although the pane is waiting for a choice. Keys typed into
// it are menu input, and Enter picks the highlighted option.
//
// The row's label must be "N. " and the nearest non-blank line above or below
// must be option N-1 or N+1 (unselected options carry no glyph: "  2. Quit"),
// so a composer draft that merely starts with "1. " still reads as a prompt.
// A two-line numbered draft ("› 1. foo" over "  2. bar") reads as a menu. The
// startup-dialog prompt scan (runtime.containsPromptIndicator) is stricter: it
// reads no "N." row after the glyph as a prompt (runtime.isNumberedMenuRow),
// neighbor or not.
func isMenuCursorRow(lines []string, i int, promptPrefix string) bool {
	rest, ok := promptLineRest(lines[i], promptPrefix)
	if !ok {
		return false
	}
	n, ok := menuOptionNumber(rest)
	if !ok {
		return false
	}
	for _, step := range []int{-1, 1} {
		for j := i + step; j >= 0 && j < len(lines); j += step {
			row := menuRowText(lines[j])
			if row == "" {
				continue
			}
			if m, ok := menuOptionNumber(row); ok && (m == n-1 || m == n+1) {
				return true
			}
			break
		}
	}
	return false
}

// menuRowText normalizes a captured menu row the way promptLineRest normalizes
// a prompt line: NBSP becomes a space, surrounding space is trimmed, and a
// leading │/┃ box border is stripped.
func menuRowText(line string) string {
	return stripLeadingBoxBorder(strings.TrimSpace(strings.ReplaceAll(line, "\u00a0", " ")))
}

// menuOptionNumber parses a numbered menu label at the start of s: a run of
// ASCII digits followed by ". ". It reports false for anything else,
// including a number too large for an int.
func menuOptionNumber(s string) (int, bool) {
	digits := 0
	for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
		digits++
	}
	if digits == 0 || !strings.HasPrefix(s[digits:], ". ") {
		return 0, false
	}
	n, err := strconv.Atoi(s[:digits])
	if err != nil {
		return 0, false
	}
	return n, true
}

// stripLeadingBoxBorder removes a leading vertical box-drawing character
// (│ U+2502 / ┃ U+2503) plus surrounding spaces from a line, so prompt detection
// can see a prompt glyph that a TUI renders inside a bordered input box (grok).
// Returns the input unchanged when there is no such border.
func stripLeadingBoxBorder(s string) string {
	s = strings.TrimLeft(s, " \t")
	r := []rune(s)
	if len(r) > 0 && (r[0] == '│' || r[0] == '┃') {
		return strings.TrimLeft(string(r[1:]), " \t")
	}
	return s
}

// WaitForRuntimeReady polls until the agent runtime's ready prompt appears in
// the pane. The bottom-most prompt-prefixed line decides (see
// paneShowsReadyPrompt): a numbered menu whose cursor row carries the prompt
// glyph, such as a startup trust dialog, is a pending choice and keeps the
// wait polling. Falls back to a fixed delay when prompt detection is
// unavailable.
func (t *Tmux) WaitForRuntimeReady(ctx context.Context, session string, rc *RuntimeConfig, timeout time.Duration) error {
	if rc == nil || rc.Tmux == nil {
		return nil
	}

	if rc.Tmux.ReadyPromptPrefix == "" {
		if rc.Tmux.ReadyDelayMs <= 0 {
			return nil
		}
		// Fallback to fixed delay when prompt detection is unavailable.
		delay := time.Duration(rc.Tmux.ReadyDelayMs) * time.Millisecond
		if delay > timeout {
			delay = timeout
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		return nil
	}

	// Resolve the agent pane once for this wait (see WaitForIdle). A failed
	// lookup is retried like a failed capture: the pane may not exist yet.
	target := ""
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		var err error
		if target == "" {
			target, err = t.agentPaneTarget(session)
		}
		// Claude-style full-screen UIs often leave the prompt above a footer of
		// blank lines, so the last 10 lines can miss a perfectly visible prompt.
		var lines []string
		if err == nil {
			lines, err = t.CapturePaneLines(target, promptObservationLines)
		}
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		if paneShowsReadyPrompt(lines, rc.Tmux.ReadyPromptPrefix) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("timeout waiting for runtime prompt")
}

// PromptObservationLines is how many trailing pane lines prompt and idle
// detection capture. Claude's welcome/idle UI can leave several blank rows
// below the prompt, so capturing only the last handful of lines misses the
// ready indicator. Runtimes that apply [PaneShowsIdlePrompt] to a pane they
// capture themselves should capture this many lines.
const PromptObservationLines = 120

// ReadyPromptEnvKey is the tmux session environment variable that carries the
// session's ready-prompt prefix. Runtimes that observe a tmux pane themselves
// publish and read the prefix under this key, so idle detection scans for the
// agent's own prompt.
const ReadyPromptEnvKey = "GC_READY_PROMPT_PREFIX"

// IdlePollInterval is the pause between two pane observations in idle
// detection.
const IdlePollInterval = 200 * time.Millisecond

// IdleRequiredObservations is how many consecutive idle pane observations idle
// detection needs: a single observation can land in the gap between two tool
// calls, when the prompt is visible but the agent is still working.
const IdleRequiredObservations = 2

// DefaultReadyPromptPrefix is the Claude Code prompt prefix used for idle detection.
// Claude Code uses ❯ (U+276F) as the prompt character.
const (
	DefaultReadyPromptPrefix = "❯ "
	// sessionReadyPromptEnvKey is the in-package name for ReadyPromptEnvKey,
	// kept so existing call sites stay unchanged.
	sessionReadyPromptEnvKey = ReadyPromptEnvKey
	// promptObservationLines is the in-package name for
	// PromptObservationLines, kept so existing call sites stay unchanged.
	promptObservationLines = PromptObservationLines
	// codexInterruptBoundaryTailBytes is the transcript tail window scanned for
	// Codex's durable interrupt acknowledgement marker.
	codexInterruptBoundaryTailBytes = 16 * 1024
	// codexInterruptBoundaryRecentLines limits detection to the newest transcript
	// entries so an older interrupt marker does not satisfy a later interrupt.
	codexInterruptBoundaryRecentLines = 12
)

func idlePromptPrefix(configured string) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	return DefaultReadyPromptPrefix
}

// snapshotPaneIdle takes one observation of the session's pane and reports
// whether it currently shows a ready prompt with no active-processing
// indicator, resolving the session's configured ready-prompt prefix first. It
// is the entry point for single-observation callers (SnapshotIdle); WaitForIdle
// resolves the prefix once and polls snapshotPaneIdleWithPrefix directly so its
// loop does not re-exec tmux show-environment on every 200ms tick.
func (t *Tmux) snapshotPaneIdle(session string) (bool, error) {
	return t.snapshotPaneIdleWithPrefix(session, t.resolveIdlePromptPrefix(session))
}

// resolveIdlePromptPrefix reads the session's configured ready-prompt prefix,
// falling back to DefaultReadyPromptPrefix when it is unset or unreadable.
func (t *Tmux) resolveIdlePromptPrefix(session string) string {
	if configured, err := t.GetEnvironment(session, sessionReadyPromptEnvKey); err == nil {
		return idlePromptPrefix(configured)
	}
	return DefaultReadyPromptPrefix
}

// snapshotPaneIdleWithPrefix is the pure pane scan behind idle detection: it
// captures the pane once and reports whether it shows promptPrefix with no
// active-processing indicator. A busy-indicator string anywhere in the capture
// is the scan's only busy reading, (false, nil): usually the live indicator,
// though a stale frame or transcript text that contains one reads the same. A
// capture showing neither an indicator string nor the prompt returns
// [runtime.ErrIdleIndeterminate]: the prompt may be scrolled away, covered by
// an alternate screen, or overwritten by a broadcast message, so its absence is
// not evidence of work. A capture error is returned verbatim so callers can
// distinguish a session that has gone away (ErrSessionNotFound / ErrNoServer)
// from a transient read failure.
func (t *Tmux) snapshotPaneIdleWithPrefix(session, promptPrefix string) (bool, error) {
	lines, err := t.CapturePaneLines(session, promptObservationLines)
	if err != nil {
		return false, err
	}
	return ClassifyIdlePane(lines, promptPrefix)
}

// ClassifyIdlePane classifies captured pane lines the way every pane-scanning
// idle check does: a busy-indicator string anywhere in lines is the busy
// reading, (false, nil); a ready prompt (PaneShowsIdlePrompt) is idle,
// (true, nil); anything else returns [runtime.ErrIdleIndeterminate], since a
// pane showing neither is not evidence of work. A pane whose bottom-most
// prompt-prefixed line is a numbered menu's cursor row (isMenuCursorRow) is
// waiting for a choice: its error is [runtime.ErrIdlePendingChoice], which
// wraps that one. The tmux idle wait and its exec twin both classify each
// capture through it.
func ClassifyIdlePane(lines []string, promptPrefix string) (bool, error) {
	if paneContainsBusyIndicator(lines) {
		return false, nil
	}
	if PaneShowsIdlePrompt(lines, promptPrefix) {
		return true, nil
	}
	if i := bottomPromptLine(lines, promptPrefix); i >= 0 && isMenuCursorRow(lines, i, promptPrefix) {
		return false, runtime.ErrIdlePendingChoice
	}
	return false, runtime.ErrIdleIndeterminate
}

// PaneShowsIdlePrompt is the pure scan behind tmux idle detection: it reports
// whether captured pane lines show promptPrefix with no active-processing
// indicator. The bottom-most prompt-prefixed line decides (see
// paneShowsReadyPrompt): a numbered menu's cursor row there is a pending
// choice, not an idle composer. It does not substitute a default for a blank
// promptPrefix; callers resolve the prefix first (DefaultReadyPromptPrefix
// when the session configures none).
//
// Runtimes that run the agent in a tmux session inside a remote box capture
// the pane over their own connection (PromptObservationLines lines) and apply
// this same scan, so their idle boundary matches local tmux exactly.
func PaneShowsIdlePrompt(lines []string, promptPrefix string) bool {
	// Check for active processing indicator in the status bar.
	// Claude Code shows "esc to interrupt" while processing — if present,
	// the agent is busy regardless of whether the prompt is visible.
	if paneContainsBusyIndicator(lines) {
		return false
	}

	// A permission prompt is not an idle boundary even though its highlighted
	// option ("❯ 1. Yes") matches the ready-prompt prefix: text delivered now
	// would answer the prompt instead of reaching the composer (#2892).
	if parseApprovalPrompt(strings.Join(lines, "\n")) != nil {
		return false
	}

	// An open AskUserQuestion dialog is no idle boundary either: its focused
	// row ("❯ 1. …") matches the ready prefix, and the nudge's Enter would
	// select that option. Nor is a dialog gc has no reader for.
	if parseQuestionDialog(lines) != nil || parseUnrecognizedDialog(lines) != nil {
		return false
	}

	return paneShowsReadyPrompt(lines, promptPrefix)
}

// SnapshotIdle reports whether the named session is at an idle interactive
// boundary right now — a ready prompt with no active-processing indicator — in
// a single non-blocking observation. It implements
// [runtime.IdleSnapshotProvider]: (false, nil) means the capture contains a
// busy-indicator string (see snapshotPaneIdleWithPrefix) and the session's
// provider family is one whose busy reading this leaf trusts
// (busyReadingTrusted). The same capture for any other family, and a pane
// showing neither an indicator string nor the ready prompt, returns
// [runtime.ErrIdleIndeterminate], as [runtime.ErrIdlePendingChoice] when the
// pane is parked on a numbered menu (ClassifyIdlePane); a busy capture whose
// family cannot be read (busyTrustFamily) is an error, as a failed capture
// is. A session that has gone away is reported as an error, not as idle.
func (t *Tmux) SnapshotIdle(session string) (bool, error) {
	idle, err := t.snapshotPaneIdle(session)
	if err != nil || idle {
		return idle, err
	}
	// The family resolves only on a busy reading.
	family, err := t.busyTrustFamily(session)
	if err != nil {
		return false, fmt.Errorf("session %q shows a busy indicator: %w", session, err)
	}
	if !busyReadingTrusted(family) {
		return false, fmt.Errorf("session %q shows a busy indicator its provider family's scan cannot vouch for: %w",
			session, runtime.ErrIdleIndeterminate)
	}
	return false, nil
}

// WaitForIdle polls until the agent appears to be at an idle prompt.
// Unlike WaitForRuntimeReady (which is for bootstrap), this is for steady-state
// idle detection — used to avoid interrupting agents mid-work.
//
// To avoid false positives during inter-tool-call gaps (where the prompt is
// visible in scrollback but the agent is actively processing), this function:
//  1. Checks for "esc to interrupt" in the pane — if present, the agent is busy.
//  2. Requires IdleRequiredObservations consecutive idle polls before
//     confirming idle state.
//
// Returns nil if the agent becomes idle within the timeout. At the timeout it
// returns ErrIdleTimeout, wrapping [runtime.ErrWaitUnobserved] as well unless
// a reading showed the session busy.
//
// Its twin is the exec provider's waitForPaneIdle loop
// (internal/runtime/exec/idle.go), which runs the same check over the exec
// connection; change the two together.
//
// With the program-status switch at shadow, the wait's outcome is recorded
// beside the program's own record (shadowIdleWait), on a reading taken after
// it is decided and before it returns, unless ctx carries
// [runtime.WithShadowCallerRecords]; the outcome returned is the scan's
// alone. With the switch on, a wait that follows an interrupt the leaf sent,
// or one its caller noted before sending its keys (Provider.NoteInterrupt),
// is also the interrupt's settle (programSettle): each poll reads the
// program's record fresh first, and the wait returns at the first root
// boundary past the pre-interrupt baseline, or at once with an error
// wrapping [runtime.ErrPendingInteraction] on a live blocked root past it.
func (t *Tmux) WaitForIdle(ctx context.Context, session string, timeout time.Duration) error {
	if settle, ok := t.programSettle(session, time.Now()); ok {
		return t.waitForIdleSettling(ctx, session, timeout, settle)
	}
	if !t.shadowing() {
		return t.waitForIdle(ctx, session, timeout)
	}
	started := time.Now()
	err := t.waitForIdle(ctx, session, timeout)
	t.shadowIdleWait(ctx, session, started, time.Now(), err)
	return err
}

// waitForIdle is WaitForIdle's scan.
func (t *Tmux) waitForIdle(ctx context.Context, session string, timeout time.Duration) error {
	return t.waitForIdleSettling(ctx, session, timeout, nil)
}

// waitForIdleSettling is WaitForIdle's scan with settle, when set, asked on
// every poll before the scan's look (programSettle): settled ends the wait
// at once, and an error ends it with that error. A settle that decides
// nothing leaves the poll to the scan.
func (t *Tmux) waitForIdleSettling(ctx context.Context, session string, timeout time.Duration, settle func() (bool, error)) error {
	// Resolved once, outside the poll loop: the prefix cannot change mid-wait,
	// and re-reading it per tick would add a tmux show-environment exec to
	// every 200ms poll.
	promptPrefix := t.resolveIdlePromptPrefix(session)
	// The agent pane likewise, so each tick costs one capture-pane. Scoped to
	// this wait: a later wait resolves again, so a respawn between waits is
	// never answered from a stale pane.
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return err
	}

	consecutiveIdle := 0
	sawBusy := false

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if settle != nil {
			settled, err := settle()
			if err != nil {
				return err
			}
			if settled {
				return nil
			}
		}
		idle, err := t.snapshotPaneIdleWithPrefix(target, promptPrefix)
		if err != nil {
			// Distinguish terminal errors from transient ones.
			// Session not found or no server means the session is gone —
			// no point in polling further.
			if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
				return err
			}
			consecutiveIdle = 0
			if err := waitForIdlePoll(ctx); err != nil {
				return err
			}
			continue
		}
		if idle {
			consecutiveIdle++
			if consecutiveIdle >= IdleRequiredObservations {
				return nil
			}
		} else {
			consecutiveIdle = 0
			sawBusy = true
		}
		if err := waitForIdlePoll(ctx); err != nil {
			return err
		}
	}
	return idleTimeout(sawBusy)
}

// idleTimeout is the error an idle or interrupt-boundary wait returns at its
// deadline: ErrIdleTimeout, wrapping [runtime.ErrWaitUnobserved] as well when
// no reading showed the session busy.
func idleTimeout(sawBusy bool) error {
	if sawBusy {
		return ErrIdleTimeout
	}
	return fmt.Errorf("%w: %w", ErrIdleTimeout, runtime.ErrWaitUnobserved)
}

func waitForIdlePoll(ctx context.Context) error {
	timer := time.NewTimer(IdlePollInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// WaitForInterruptBoundary waits, before the next user turn is injected,
// until the turn an interrupt sent at since was stopping has ended. For Codex
// that is the session's own rollout recording no running turn
// (waitForCodexInterruptBoundary), which a session interrupted between turns
// does at once.
//
// With the program-status switch at shadow, a wait that ran is recorded as
// the interrupt's settle beside the program's own record (shadowSettleWait),
// on a reading taken before it returns; the outcome returned is the
// rollout's alone.
func (t *Tmux) WaitForInterruptBoundary(ctx context.Context, session string, since time.Time, timeout time.Duration) error {
	if !t.shadowing() {
		return t.waitForInterruptBoundary(ctx, session, since, timeout)
	}
	mark, marked := t.takeShadowInterrupt(session, time.Now())
	if !marked {
		// No interrupt of gc's own was noted (a soft Escape interrupt sends
		// keys, not Interrupt): the position now stands in for it.
		if s, ok := t.shadowRead(session); ok {
			mark, marked = shadowInterrupt{baseline: s.Baseline(), at: since}, true
		}
	}
	err := t.waitForInterruptBoundary(ctx, session, since, timeout)
	if marked && !errors.Is(err, runtime.ErrInteractionUnsupported) {
		t.shadowSettleWait(session, mark, time.Now(), err)
	}
	return err
}

// waitForInterruptBoundary is WaitForInterruptBoundary's rollout wait.
func (t *Tmux) waitForInterruptBoundary(ctx context.Context, session string, since time.Time, timeout time.Duration) error {
	provider, _ := t.GetEnvironment(session, "GC_PROVIDER")
	switch sessionlog.ProviderFamily(strings.TrimSpace(provider)) {
	case "", "codex":
		// Continue below. GC_PROVIDER carries the configured provider name,
		// so a wrapped Codex seat (for example "codex-strip") belongs to the
		// codex family. Empty provider env can happen in tests or with older
		// sessions; fall back to process-tree detection.
	default:
		return runtime.ErrInteractionUnsupported
	}
	if strings.TrimSpace(provider) == "" && !t.targetLooksLikeProvider(session, "codex") {
		return runtime.ErrInteractionUnsupported
	}
	// The boundary is read from the rollout the session's own Codex holds
	// open (see codexRolloutOf), never the newest rollout under a home that
	// other sessions share. A session whose rollout cannot be named has no
	// boundary to wait for, as before when it had no CODEX_HOME.
	rollout := t.codexRolloutOf(session)
	if rollout == "" {
		return runtime.ErrInteractionUnsupported
	}
	return waitForCodexInterruptBoundary(ctx, rollout, since, timeout)
}

// waitForCodexInterruptBoundary waits until the Codex rollout at path records
// no running turn (codexRolloutTurnState reads idle): the interrupted turn
// ended, whether the interrupt aborted it or it completed before the interrupt
// landed. Codex records nothing when an interrupt reaches it between turns, so
// a session that was running no turn reads that way at once and the wait
// returns at once. Where the rollout cannot tell (it records no lifecycle
// event, ends in a torn row, or its latest turn start lies beyond the
// lifecycle scan), the rollout written since since recording the interrupted
// turn's turn_aborted marker ends the wait. At the timeout it returns
// ErrIdleTimeout, wrapping [runtime.ErrWaitUnobserved] as well unless a poll
// read the rollout recording a running turn.
func waitForCodexInterruptBoundary(ctx context.Context, path string, since time.Time, timeout time.Duration) error {
	sawRunning := false
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch codexRolloutTurnState(path) {
		case codexTurnIdle:
			return nil
		case codexTurnRunning:
			sawRunning = true
		}
		if info, err := os.Stat(path); err == nil && !info.ModTime().Before(since) {
			tail, err := readFileTail(path, codexInterruptBoundaryTailBytes)
			if err == nil && codexTranscriptTailContainsTurnAborted(tail) {
				return nil
			}
		}
		if err := waitForIdlePoll(ctx); err != nil {
			return err
		}
	}
	return idleTimeout(sawRunning)
}

// codexTurnState is one reading of a Codex rollout's latest turn.
type codexTurnState int

const (
	// codexTurnUnknown: the rollout cannot be read, or its activity cannot
	// be told.
	codexTurnUnknown codexTurnState = iota
	// codexTurnIdle: the rollout records its latest turn start as ended.
	codexTurnIdle
	// codexTurnRunning: the rollout records a turn start with no end.
	codexTurnRunning
)

// codexRolloutTurnState reads the Codex rollout at path the way the
// session's activity is read (sessionlog.ExtractCodexTailMeta): idle when its
// latest turn start has ended, running when it has not, and unknown when the
// rollout cannot be read or its activity cannot be told.
func codexRolloutTurnState(path string) codexTurnState {
	meta, err := sessionlog.ExtractCodexTailMeta(path)
	if err != nil || meta == nil {
		return codexTurnUnknown
	}
	switch meta.Activity {
	case "idle":
		return codexTurnIdle
	case "in-turn":
		return codexTurnRunning
	default:
		return codexTurnUnknown
	}
}

func readFileTail(path string, maxBytes int64) (_ string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	offset := info.Size() - maxBytes
	if offset < 0 {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// codexTranscriptTailContainsTurnAborted reports whether one of the last
// codexInterruptBoundaryRecentLines rollout rows records an interrupted turn.
// Codex has recorded it as a <turn_aborted> user message and, since
// codex-cli 0.162.1, as a <turn_aborted> developer message followed by a
// turn_aborted event.
func codexTranscriptTailContainsTurnAborted(tail string) bool {
	lines := strings.Split(strings.TrimSpace(tail), "\n")
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < codexInterruptBoundaryRecentLines; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		seen++
		if codexRowIsTurnAbortedEvent(line) {
			return true
		}
		if !strings.Contains(line, "<turn_aborted>") {
			continue
		}
		if strings.Contains(line, `"role":"user"`) || strings.Contains(line, `"role": "user"`) ||
			strings.Contains(line, `"role":"developer"`) || strings.Contains(line, `"role": "developer"`) ||
			strings.Contains(line, `"type":"user_message"`) || strings.Contains(line, `"type": "user_message"`) {
			return true
		}
	}
	return false
}

// codexRowIsTurnAbortedEvent reports whether a rollout row is Codex's
// turn_aborted event.
func codexRowIsTurnAbortedEvent(line string) bool {
	var row struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
		} `json:"payload"`
	}
	return json.Unmarshal([]byte(line), &row) == nil && row.Type == "event_msg" && row.Payload.Type == "turn_aborted"
}

// claudeBusySpinnerRe matches Claude Code's live "working" spinner footer: an
// elapsed timer with a token-stream / interrupt suffix in parentheses, e.g.
// "(2m 28s · ↓ 10.9k tokens)", "(28m 11s • esc to interrupt)", or, once a turn
// passes an hour, "(1h 2m 3s · ↓ 18.5k tokens)". Current Claude Code (notably
// bypass-permissions mode) shows this spinner instead of a bare "esc to
// interrupt" string while busy. Anchored on "(<digits><h|m|s>" before the
// "·"/"•" separator so it does NOT match idle chrome — "(ctrl+o to expand)",
// "(main)", "⏱️ Jun 4 02:57:04", or the "✻ Worked for 3m 38s" done marker.
var claudeBusySpinnerRe = regexp.MustCompile(`\([0-9]+[hms][^)]*[·•]`)

// claudeBareGerundSpinnerRe matches Claude Code's spinner row before it has
// gained the elapsed-timer suffix claudeBusySpinnerRe matches -- e.g.
// "· Tinkering…" or "✢ Clauding…" -- which is how Claude Code 2.1.x renders
// for roughly the first second of a turn, before token streaming appends
// "(Nm/Ns · ...)". The row must start the line with one of the spinner frames
// Claude Code ships across platforms (· ✢ ✳ * ✶ ✻ ✽), then one space and a
// single word ending in "…". Any spelling of the word matches, so hyphenated,
// apostrophized, and accented verbs ("Dilly-dallying…", "Beboppin'…",
// "Flambéing…") read busy, while transcript prose ("- Loading…",
// "Status: Pending…", "1. Fixing…"), codex's "•" bullets, and the
// "✻ Worked for 1m 49s" done marker do not. A transcript line that itself
// starts with a frame glyph and a lone word ending in "…" (a "* Loading…"
// bullet) still reads busy.
var claudeBareGerundSpinnerRe = regexp.MustCompile(`^\s*[·✢✳✶✻✽*] [^\s…]+…`)

// paneContainsBusyIndicator checks captured pane lines for signs that the agent
// is actively processing. Agent TUIs surface this differently: older Claude Code
// and Codex show "esc to interrupt"; current Claude Code shows a live spinner
// with an elapsed timer + token stream (claudeBusySpinnerRe) or, for roughly
// the first second of a turn, the bare glyph+gerund form
// (claudeBareGerundSpinnerRe); Gemini shows its own cancel / shell-tool
// strings.
func paneContainsBusyIndicator(lines []string) bool {
	for _, line := range lines {
		if strings.Contains(line, "esc to interrupt") ||
			strings.Contains(line, "Press Esc or Ctrl+C to cancel") ||
			strings.Contains(line, "[current working directory ") ||
			claudeBusySpinnerRe.MatchString(line) ||
			claudeBareGerundSpinnerRe.MatchString(line) {
			return true
		}
	}
	return false
}

// paneContainsAuthFailure reports whether the pane shows a provider
// authentication banner that no retry can clear.
func paneContainsAuthFailure(lines []string) bool {
	for _, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "login expired") ||
			strings.Contains(lower, "please run /login") ||
			strings.Contains(lower, "oauth token has expired") ||
			strings.Contains(lower, "authentication_error") {
			return true
		}
	}
	return false
}

// authBannerTailLines bounds authBannerRegion when no echo of the sent message
// is visible above the composer.
const authBannerTailLines = 15

// authBannerRegion returns the captured lines that can only hold the
// provider's reply to message: the transcript between the last echo of
// message and the live composer. The composer box (located as
// paneShowsDrainedComposer locates it) is dropped, so a staged draft is never
// read as a banner, and so are the echo and its wrapped rows, so a nudge that
// quotes a banner does not match itself. Without a visible echo, only the
// authBannerTailLines rows above the composer are kept, so a banner from an
// earlier turn far up the scrollback does not count.
func authBannerRegion(lines []string, message string) []string {
	cut := len(lines)
	live := -1
	for i, line := range lines {
		for _, marker := range stagedDraftMarkers {
			if matchesPromptPrefix(line, marker.promptPrefix) {
				live = i
			}
		}
	}
	if live >= 0 {
		cut = live
		frameStart := live
		for frameStart > 0 && !isDialogRule(lines[frameStart-1]) {
			frameStart--
		}
		if frameStart > 0 {
			if _, ok := readClaudeInput(lines[frameStart-1:]); ok {
				cut = frameStart - 1
			}
		}
	}
	above := lines[:cut]

	sent := strings.Join(strings.Fields(message), " ")
	echo := -1
	consumed := ""
	if sent != "" {
	search:
		for i := len(above) - 1; i >= 0; i-- {
			for _, marker := range stagedDraftMarkers {
				rest, ok := promptLineRest(above[i], marker.promptPrefix)
				if !ok {
					continue
				}
				rest = strings.Join(strings.Fields(rest), " ")
				if rest != "" && strings.HasPrefix(sent, rest) {
					echo = i
					consumed = rest
					break search
				}
			}
		}
	}
	if echo < 0 {
		if len(above) > authBannerTailLines {
			return above[len(above)-authBannerTailLines:]
		}
		return above
	}
	// Skip the rest of the echo: its wrapped rows and, for a multi-paragraph
	// message, the blank rows between paragraphs. Rows are consumed in order
	// against the collapsed message, so the skip ends exactly where the echo
	// does and blank rows after the full echo stay in the region.
	start := echo + 1
	for start < len(above) && consumed != sent {
		row := strings.Join(strings.Fields(above[start]), " ")
		if row == "" {
			if len(consumed) >= len(sent) {
				break
			}
			start++
			continue
		}
		candidate := consumed + " " + row
		if !strings.HasPrefix(sent, candidate) {
			break
		}
		consumed = candidate
		start++
	}
	return above[start:]
}

// paneShowsDrainedComposer reports whether the last visible composer is bare.
// A staged-paste placeholder, restored draft, or wrapped input keeps delivery
// unconfirmed even when it differs from the sent message. Prompt lines and
// placeholders above the last known-family prompt belong to the transcript.
// Dim placeholder text must already be removed (see captureInputLines).
func paneShowsDrainedComposer(lines []string) bool {
	live := -1
	prefix := ""
	for i, line := range lines {
		for _, marker := range stagedDraftMarkers {
			if matchesPromptPrefix(line, marker.promptPrefix) {
				live, prefix = i, marker.promptPrefix
			}
		}
	}
	if live < 0 {
		return false
	}
	for _, line := range lines[live:] {
		for _, marker := range stagedDraftMarkers {
			if strings.Contains(line, marker.marker) {
				return false
			}
		}
	}
	// A provider-looking prompt on a wrapped row is still part of Claude's
	// framed draft. Keep the surrounding input box when locating its start.
	frameStart := live
	for frameStart > 0 && !isDialogRule(lines[frameStart-1]) {
		frameStart--
	}
	if frameStart > 0 {
		if in, ok := readClaudeInput(lines[frameStart-1:]); ok {
			return in.empty()
		}
	}
	remainder, observed := lastComposerRemainder(lines[live:live+1], prefix)
	return observed && strings.TrimSpace(remainder) == ""
}

// lastComposerRemainder returns the text after the ready-prompt prefix on the
// LAST captured line that matches it -- the live composer, since any earlier
// match is a scrollback transcript entry -- and whether any line matched at
// all. Mirrors matchesPromptPrefix's normalization (NBSP folding, box-border
// stripping) so a line it would call a match also yields a remainder here.
func lastComposerRemainder(lines []string, readyPromptPrefix string) (string, bool) {
	normalizedPrefix := strings.ReplaceAll(readyPromptPrefix, "\u00a0", " ")
	prefixTrimmed := strings.TrimSpace(normalizedPrefix)

	var remainder string
	var observed bool
	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\u00a0", " "))
		for _, cand := range []string{trimmed, stripLeadingBoxBorder(trimmed)} {
			switch {
			case strings.HasPrefix(cand, normalizedPrefix):
				remainder, observed = cand[len(normalizedPrefix):], true
			case prefixTrimmed != "" && cand == prefixTrimmed:
				remainder, observed = "", true
			default:
				continue
			}
			break
		}
	}
	return remainder, observed
}

// firstNRunes returns the first n runes of s, or all of s when it has n
// runes or fewer.
func firstNRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// GetSessionInfo returns detailed information about a session.
func (t *Tmux) GetSessionInfo(name string) (*SessionInfo, error) {
	format := "#{session_name}|#{session_windows}|#{session_created}|#{session_attached}|#{session_activity}|#{session_last_attached}"
	out, err := t.run("list-sessions", "-F", format, "-f", fmt.Sprintf("#{==:#{session_name},%s}", name))
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, ErrSessionNotFound
	}

	parts := strings.Split(out, "|")
	if len(parts) < 4 {
		return nil, fmt.Errorf("unexpected session info format: %s", out)
	}

	windows := 0
	_, _ = fmt.Sscanf(parts[1], "%d", &windows) // non-fatal: defaults to 0 on parse error

	// Convert unix timestamp to formatted string for consumers.
	created := parts[2]
	var createdUnix int64
	if _, err := fmt.Sscanf(created, "%d", &createdUnix); err == nil && createdUnix > 0 {
		created = time.Unix(createdUnix, 0).Format("2006-01-02 15:04:05")
	}

	clients, clientsErr := parseAttachedClients(parts[3])
	info := &SessionInfo{
		Name:     parts[0],
		Windows:  windows,
		Created:  created,
		Attached: clientsErr == nil && clients > 0,
	}

	// Activity and last attached are optional (may not be present in older tmux)
	if len(parts) > 4 {
		info.Activity = parts[4]
	}
	if len(parts) > 5 {
		info.LastAttached = parts[5]
	}

	return info, nil
}

// ApplyTheme sets the status bar style for a session.
func (t *Tmux) ApplyTheme(session string, theme Theme) error {
	_, err := t.run("set-option", "-t", session, "status-style", theme.Style())
	return err
}

// roleIcons maps role names to display icons for the status bar.
// Uses centralized emojis from constants package.
// Includes legacy keys ("coordinator", "health-check") for backwards compatibility.
var roleIcons = roleEmoji

// SetStatusFormat configures the left side of the status bar.
// Shows compact identity: icon + minimal context
func (t *Tmux) SetStatusFormat(session, rig, worker, role string) error {
	// Get icon for role (empty string if not found)
	icon := roleIcons[role]

	// Compact format - icon already identifies role
	// Mayor: 🎩 Mayor
	// Crew:  👷 gastown/crew/max (full path)
	// Polecat: 😺 gastown/Toast
	var left string
	if rig == "" {
		// Town-level agent (Mayor, Deacon) - keep as-is
		left = fmt.Sprintf("%s %s ", icon, worker)
	} else {
		// Rig agents - use session name (already in prefix format: gt-crew-gus)
		left = fmt.Sprintf("%s %s ", icon, session)
	}

	if _, err := t.run("set-option", "-t", session, "status-left-length", "25"); err != nil {
		return err
	}
	_, err := t.run("set-option", "-t", session, "status-left", left)
	return err
}

// SetDynamicStatus configures the right side with dynamic content.
// Uses a shell command that tmux calls periodically to get current status.
func (t *Tmux) SetDynamicStatus(session string) error {
	if err := validateSessionName(session); err != nil {
		return err
	}

	// tmux calls this command every status-interval seconds
	// gt status-line reads env vars and mail to build the status
	right := fmt.Sprintf(`#(gt status-line --session=%s 2>/dev/null) %%H:%%M`, session)

	if _, err := t.run("set-option", "-t", session, "status-right-length", "80"); err != nil {
		return err
	}
	// Set faster refresh for more responsive status
	if _, err := t.run("set-option", "-t", session, "status-interval", "5"); err != nil {
		return err
	}
	_, err := t.run("set-option", "-t", session, "status-right", right)
	return err
}

// ConfigureGasTownSession applies full Gas Town theming to a session.
// This is a convenience method that applies theme, status format, and dynamic status.
func (t *Tmux) ConfigureGasTownSession(session string, theme Theme, rig, worker, role string) error {
	if err := t.ApplyTheme(session, theme); err != nil {
		return fmt.Errorf("applying theme: %w", err)
	}
	if err := t.SetStatusFormat(session, rig, worker, role); err != nil {
		return fmt.Errorf("setting status format: %w", err)
	}
	if err := t.SetDynamicStatus(session); err != nil {
		return fmt.Errorf("setting dynamic status: %w", err)
	}
	if err := t.SetMailClickBinding(session); err != nil {
		return fmt.Errorf("setting mail click binding: %w", err)
	}
	if err := t.SetFeedBinding(session); err != nil {
		return fmt.Errorf("setting feed binding: %w", err)
	}
	if err := t.SetAgentsBinding(session); err != nil {
		return fmt.Errorf("setting agents binding: %w", err)
	}
	if err := t.SetCycleBindings(session); err != nil {
		return fmt.Errorf("setting cycle bindings: %w", err)
	}
	if err := t.EnableMouseMode(session); err != nil {
		return fmt.Errorf("enabling mouse mode: %w", err)
	}
	return nil
}

// EnableMouseMode enables mouse support and clipboard integration for a tmux session.
// This allows clicking to select panes/windows, scrolling with mouse wheel,
// and dragging to resize panes. Hold Shift for native terminal text selection.
// Also enables clipboard integration so copied text goes to system clipboard.
func (t *Tmux) EnableMouseMode(session string) error {
	if _, err := t.run("set-option", "-t", session, "mouse", "on"); err != nil {
		return err
	}
	// Enable clipboard integration with terminal (OSC 52)
	// This allows copying text to system clipboard when selecting with mouse
	_, err := t.run("set-option", "-t", session, "set-clipboard", "on")
	return err
}

// IsInsideTmux checks if the current process is running inside a tmux session.
// This is detected by the presence of the TMUX environment variable.
func IsInsideTmux() bool {
	return os.Getenv("TMUX") != ""
}

// SetMailClickBinding configures left-click on status-right to show mail preview.
// This creates a popup showing the first unread message when clicking the mail icon area.
//
// The binding is conditional: it only activates in Gas Town sessions (those matching
// a registered rig prefix or "hq-"). In non-GT sessions, the user's original
// MouseDown1StatusRight binding (if any) is preserved.
// See: https://github.com/steveyegge/gastown/issues/1548
func (t *Tmux) SetMailClickBinding(_ string) error {
	// Skip if already configured — preserves user's original fallback from first call
	if t.isGTBinding("root", "MouseDown1StatusRight") {
		return nil
	}
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	fallback := t.getKeyBinding("root", "MouseDown1StatusRight")
	if fallback == "" {
		// No prior binding — do nothing in non-GT sessions
		fallback = ":"
	}
	_, err := t.run("bind-key", "-T", "root", "MouseDown1StatusRight",
		"if-shell", ifShell,
		"display-popup -E -w 60 -h 15 'gt mail peek || echo No unread mail'",
		fallback)
	return err
}

// RespawnPaneWithWorkDir kills all processes in a pane and starts a new command
// in the specified working directory, instantly restarting an agent in place.
// The pane parameter is a pane ID (e.g., "%0"), a session:window.pane target,
// or a session name. A session name is resolved to its agent pane
// (agentPaneTarget), never the active pane: "=name:" would kill whichever pane
// a human left focused and leave the old agent running.
func (t *Tmux) RespawnPaneWithWorkDir(pane, workDir, command string) error {
	return t.respawnPaneWithWorkDir(pane, workDir, command, runtime.ProgramStatusArm{})
}

// respawnPaneWithWorkDir is RespawnPaneWithWorkDir re-arming the pane's
// program-status capture as arm declares (see program_capture.go). Every
// respawn runs one list (respawnPaneList): respawn-pane, its marker, then
// the capture commands. An armed respawn sets a new nonce, unsets the
// previous incarnation's record and runs pipe-pane -O replacing the previous
// tap, which reads EOF after its nonce is gone, so its last write cannot
// land. The previous pipe is never closed ahead of the respawn: pipe-pane
// fails on an exited pane, which would refuse to respawn a dead agent. A
// list that fails after the marker printed respawned the pane: the capture
// failure is logged and the respawn succeeds; heal re-arms the pane.
//
// An unarmed respawn (undeclared, the gate refused, or the switch off) runs
// the command as RespawnPaneWithWorkDir always has and removes, after the
// marker, the capture an earlier incarnation was armed with: tmux keeps a
// pane's options and pipe across respawn-pane, so the old tap would vouch
// for the new program under its nonce. While the switch is not off that is
// whatever capture the pane carries (disarmCommands). While it is off it is
// only a capture bound to the pane (disarmIfArmedCommands), so a pane never
// armed is left as it was, a pipe of its own included, and a capture armed
// before the switch went off is not read valid for the new program once the
// switch is back on.
func (t *Tmux) respawnPaneWithWorkDir(pane, workDir, command string, arm runtime.ProgramStatusArm) error {
	target, err := t.agentPaneTarget(pane)
	if err != nil {
		return err
	}
	if plan := t.planCapture(arm); plan != nil {
		followErr, err := t.runRespawnList(target, workDir, t.wrapPaneCommand(plan.execPaneRoot(plan.wrapRelay(command))), plan.armCommands(target, true))
		t.programArms.noteArmed(plan)
		if err != nil {
			return err
		}
		if followErr != nil {
			_, _ = fmt.Fprintf(captureWarningOut, "warning: pane %s: re-arming program-status capture: %v\n", target, followErr)
		}
		return nil
	}
	disarm := disarmIfArmedCommands(target)
	if t.programStatusMode() != runtime.ProgramStatusOff {
		disarm = disarmCommands(target)
	}
	followErr, err := t.runRespawnList(target, workDir, t.wrapPaneCommand(command), disarm)
	if err != nil {
		return err
	}
	if followErr != nil {
		_, _ = fmt.Fprintf(captureWarningOut, "warning: pane %s: removing program-status capture: %v\n", target, followErr)
	}
	return nil
}

// ClearHistory clears the scrollback history buffer for a pane.
// This resets copy-mode display from [0/N] to [0/0].
// The pane parameter is a pane ID (e.g., "%0"), a session:window.pane target,
// or a session name, which clears its agent pane (agentPaneTarget).
func (t *Tmux) ClearHistory(pane string) error {
	target, err := t.agentPaneTarget(pane)
	if err != nil {
		return err
	}
	_, err = t.run("clear-history", "-t", target)
	return err
}

// SetRemainOnExit controls whether a pane stays around after its process exits.
// When on, the pane remains with "[Exited]" status, allowing respawn-pane to restart it.
// When off (default), the pane is destroyed when its process exits.
// This is essential for handoff: set on before killing processes, so respawn-pane works.
func (t *Tmux) SetRemainOnExit(pane string, on bool) error {
	value := "on"
	if !on {
		value = "off"
	}
	_, err := t.run("set-option", "-t", pane, "remain-on-exit", value)
	return err
}

// SwitchClient switches the current tmux client to a different session.
// Used after remote recycle to move the user's view to the recycled session.
func (t *Tmux) SwitchClient(targetSession string) error {
	_, err := t.run("switch-client", "-t", targetSession)
	return err
}

// SetCrewCycleBindings sets up C-b n/p to cycle through sessions.
// This is now an alias for SetCycleBindings - the unified command detects
// session type automatically.
//
// IMPORTANT: We pass #{session_name} to the command because run-shell doesn't
// reliably preserve the session context. tmux expands #{session_name} at binding
// resolution time (when the key is pressed), giving us the correct session.
func (t *Tmux) SetCrewCycleBindings(session string) error {
	return t.SetCycleBindings(session)
}

// SetTownCycleBindings sets up C-b n/p to cycle through sessions.
// This is now an alias for SetCycleBindings - the unified command detects
// session type automatically.
func (t *Tmux) SetTownCycleBindings(session string) error {
	return t.SetCycleBindings(session)
}

// selectBindingLine returns the line of `tmux list-keys -T <table>` output that
// binds key, or "" if the key is not bound in that table.
//
// The single-key query form (list-keys -T <table> <key>) is not usable: on tmux
// 3.7b it returns zero bytes with exit code 0 for a binding that demonstrably
// exists, so an empty result can't be distinguished from "no binding".
func selectBindingLine(output, key string) string {
	for _, l := range strings.Split(output, "\n") {
		fields := strings.Fields(l)
		for i, f := range fields {
			if f == "-T" && i+2 < len(fields) {
				// Skip the table name; the next field is the key.
				if fields[i+2] == key {
					return l
				}
				break
			}
		}
	}
	return ""
}

// isGTBinding checks if the given key already has a Gas Town if-shell binding.
// Used to skip redundant re-binding on repeated ConfigureGasTownSession calls,
// preserving the user's original fallback captured on the first call.
func (t *Tmux) isGTBinding(table, key string) bool {
	// Table form, not the single-key form — see selectBindingLine.
	output, err := t.run("list-keys", "-T", table)
	if err != nil || output == "" {
		return false
	}
	// Scope the check to the row for this key. Against the whole table it would
	// report "already a Gas Town binding" for every key as soon as any GT
	// binding existed — do not "simplify" this back to output.
	line := selectBindingLine(output, key)
	if line == "" {
		return false
	}
	// GT bindings use if-shell with a run-shell/display-popup invoking "gt ".
	// Require both "if-shell" and "gt " to avoid false positives on user
	// bindings that happen to contain "gt " without the if-shell guard.
	return strings.Contains(line, "if-shell") && strings.Contains(line, "gt ")
}

// getKeyBinding returns the current tmux command bound to the given key in the
// specified key table. Returns empty string if no binding exists or if querying
// fails. This is used to capture user bindings before overwriting them, so the
// original binding can be preserved in the else branch of an if-shell guard.
//
// The returned string is a tmux command (e.g., "next-window", "run-shell 'lazygit'")
// suitable for use as a command argument to bind-key or if-shell.
//
// If the existing binding is already a Gas Town if-shell binding (detected by
// the presence of both "if-shell" and "gt " in the output), it is treated as
// no prior binding to avoid recursive wrapping on repeated calls.
func (t *Tmux) getKeyBinding(table, key string) string {
	// tmux list-keys -T <table> <key> (the single-key query form) outputs a
	// line like:
	//   bind-key -T prefix g if-shell "..." "run-shell 'gt agents menu'" ":"
	// We need to extract just the command portion.
	//
	// The single-key form is NOT used here: on tmux 3.7b it returns zero
	// bytes with exit code 0 for a binding that demonstrably exists (verified
	// against both a fresh test socket and the default socket), so an
	// empty-output check can't distinguish "no binding" from "this tmux
	// version doesn't support the single-key query". Instead, list the whole
	// table and select the row for our key — confirmed working on 3.7b.
	//
	// Assumed format (tested with tmux 3.3+):
	//   bind-key [-r] -T <table> <key> <command...>
	// If tmux changes this format, parsing fails safely (returns ""),
	// which causes the caller to use its default fallback.
	output, err := t.run("list-keys", "-T", table)
	if err != nil || output == "" {
		return ""
	}

	line := selectBindingLine(output, key)
	if line == "" {
		return ""
	}

	// If this is already a Gas Town binding (from a previous ConfigureGasTownSession call),
	// don't capture it — we'd end up wrapping our own if-shell in another if-shell.
	// We check for both "if-shell" and "gt " to avoid false-positiving on user
	// bindings that happen to contain the substring "gt ".
	if strings.Contains(line, "if-shell") && strings.Contains(line, "gt ") {
		return ""
	}

	// Parse the binding command from the selected line.
	// Format: "bind-key [-r] -T <table> <key> <command...>"
	// We need everything after the key name.
	fields := strings.Fields(line)
	keyIdx := -1
	for i, f := range fields {
		if f == "-T" && i+2 < len(fields) {
			// Skip table name, the next field is the key
			keyIdx = i + 2
			break
		}
	}
	if keyIdx < 0 || keyIdx >= len(fields)-1 {
		return ""
	}

	// Everything after the key is the command
	// Rejoin from keyIdx+1 onward, but we need to preserve the original spacing.
	// Find the key token in the original string and take everything after it.
	idx := strings.Index(line, " "+fields[keyIdx]+" ")
	if idx < 0 {
		return ""
	}
	cmd := strings.TrimSpace(line[idx+len(" "+fields[keyIdx]+" "):])
	if cmd == "" {
		return ""
	}

	return cmd
}

// safePrefixRe matches the character set guaranteed by beadsPrefixRegexp in
// internal/rig/manager.go.  Used as defense-in-depth: if rigs.json is
// hand-edited with regex metacharacters or shell-special chars, we skip the
// entry rather than injecting it into a grep -Eq / tmux if-shell fragment.
var safePrefixRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{0,19}$`)

// PrefixResolver is a function that returns all registered session prefixes.
// In gastown this was config.AllRigPrefixes(townRoot). Callers inject their
// own resolver to avoid coupling tmux to the config package.
var PrefixResolver func() []string

// sessionPrefixPattern returns a grep -Eq pattern that matches any registered
// session name. The pattern is built dynamically from PrefixResolver (if set)
// so that rigs beyond the defaults are recognized.
//
// Example output: "^(bd|db|fa|gl|gt|hq|la|lc)-"
func sessionPrefixPattern() string {
	seen := map[string]bool{"hq": true, "gc": true} // always include defaults
	if PrefixResolver != nil {
		for _, p := range PrefixResolver() {
			if safePrefixRe.MatchString(p) {
				seen[p] = true
			}
		}
	}
	sorted := make([]string, 0, len(seen))
	for p := range seen {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	return "^(" + strings.Join(sorted, "|") + ")-"
}

// SetCycleBindings sets up C-b n/p to cycle through related sessions.
// The gt cycle command automatically detects the session type and cycles
// within the appropriate group:
// - Town sessions: Mayor ↔ Deacon
// - Crew sessions: All crew members in the same rig
//
// IMPORTANT: These bindings are conditional - they only run gt cycle for
// Gas Town sessions (those matching a registered rig prefix or "hq-").
// For non-GT sessions, the user's original binding is preserved. If no
// prior binding existed, the tmux defaults (next-window/previous-window)
// are used.
// See: https://github.com/steveyegge/gastown/issues/13
// See: https://github.com/steveyegge/gastown/issues/1548
//
// IMPORTANT: We pass #{session_name} to the command because run-shell doesn't
// reliably preserve the session context. tmux expands #{session_name} at binding
// resolution time (when the key is pressed), giving us the correct session.
func (t *Tmux) SetCycleBindings(_ string) error {
	// Skip if already configured — preserves user's original fallback from first call
	if t.isGTBinding("prefix", "n") {
		return nil
	}
	pattern := sessionPrefixPattern()
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", pattern)

	// Capture existing bindings before overwriting, falling back to tmux defaults
	nextFallback := t.getKeyBinding("prefix", "n")
	if nextFallback == "" {
		nextFallback = "next-window"
	}
	prevFallback := t.getKeyBinding("prefix", "p")
	if prevFallback == "" {
		prevFallback = "previous-window"
	}

	// C-b n → gt cycle next for Gas Town sessions, original binding otherwise
	if _, err := t.run("bind-key", "-T", "prefix", "n",
		"if-shell", ifShell,
		"run-shell 'gt cycle next --session #{session_name}'",
		nextFallback); err != nil {
		return err
	}
	// C-b p → gt cycle prev for Gas Town sessions, original binding otherwise
	if _, err := t.run("bind-key", "-T", "prefix", "p",
		"if-shell", ifShell,
		"run-shell 'gt cycle prev --session #{session_name}'",
		prevFallback); err != nil {
		return err
	}
	return nil
}

// SetFeedBinding configures C-b a to jump to the activity feed window.
// This creates the feed window if it doesn't exist, or switches to it if it does.
// Uses `gt feed --window` which handles both creation and switching.
//
// IMPORTANT: This binding is conditional - it only runs for Gas Town sessions
// (those matching a registered rig prefix or "hq-"). For non-GT sessions, the
// user's original binding is preserved. If no prior binding existed, the key
// press is silently ignored.
// See: https://github.com/steveyegge/gastown/issues/13
// See: https://github.com/steveyegge/gastown/issues/1548
func (t *Tmux) SetFeedBinding(_ string) error {
	// Skip if already configured — preserves user's original fallback from first call
	if t.isGTBinding("prefix", "a") {
		return nil
	}
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	fallback := t.getKeyBinding("prefix", "a")
	if fallback == "" {
		// No prior binding — do nothing in non-GT sessions
		fallback = ":"
	}
	_, err := t.run("bind-key", "-T", "prefix", "a",
		"if-shell", ifShell,
		"run-shell 'gt feed --window'",
		fallback)
	return err
}

// SetAgentsBinding configures C-b g to open the agent switcher popup menu.
// This runs `gt agents menu` which displays a tmux popup with all Gas Town agents.
//
// IMPORTANT: This binding is conditional - it only runs for Gas Town sessions
// (those matching a registered rig prefix or "hq-"). For non-GT sessions, the
// user's original binding is preserved. If no prior binding existed, the key
// press is silently ignored.
// See: https://github.com/steveyegge/gastown/issues/1548
func (t *Tmux) SetAgentsBinding(_ string) error {
	// Skip if already configured — preserves user's original fallback from first call
	if t.isGTBinding("prefix", "g") {
		return nil
	}
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	fallback := t.getKeyBinding("prefix", "g")
	if fallback == "" {
		// No prior binding — do nothing in non-GT sessions
		fallback = ":"
	}
	_, err := t.run("bind-key", "-T", "prefix", "g",
		"if-shell", ifShell,
		"run-shell 'gt agents menu'",
		fallback)
	return err
}

// GetSessionCreatedUnix returns the Unix timestamp when a session was created.
// Returns 0 if the session doesn't exist or can't be queried.
func (t *Tmux) GetSessionCreatedUnix(session string) (int64, error) {
	out, err := t.run("display-message", "-t", paneTarget(session), "-p", "#{session_created}")
	if err != nil {
		return 0, err
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing session_created %q: %w", out, err)
	}
	return ts, nil
}

// CurrentSessionName returns the tmux session name for the current process.
// Uses TMUX_PANE for precise targeting — without it, display-message can
// return an arbitrary session when multiple sessions share a socket.
// Returns empty string if not in tmux.
func CurrentSessionName() string {
	tmuxEnv := os.Getenv("TMUX")
	if tmuxEnv == "" {
		return ""
	}
	// Prefer TMUX_PANE (e.g., "%5") for precise targeting. Without -t,
	// display-message returns the most recently active session, which
	// may not be ours when multiple sessions share the default socket.
	pane := os.Getenv("TMUX_PANE")
	var out []byte
	var err error
	if pane != "" {
		out, err = exec.Command("tmux", "display-message", "-t", pane, "-p", "#{session_name}").Output()
	} else {
		out, err = exec.Command("tmux", "display-message", "-p", "#{session_name}").Output()
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// CleanupOrphanedSessions scans for zombie Gas Town sessions and kills them.
// A zombie session is one where tmux is alive but the Claude process has died.
// This runs at `gt start` time to prevent session name conflicts and resource accumulation.
//
// The isGTSession predicate identifies Gas Town sessions (e.g. runtime.IsKnownSession).
// It is passed as a parameter to avoid a circular import from tmux → session.
//
// Returns:
//   - cleaned: number of zombie sessions that were killed
//   - err: error if session listing failed (individual kill errors are logged but not returned)
func (t *Tmux) CleanupOrphanedSessions(isGTSession func(string) bool) (cleaned int, err error) {
	sessions, err := t.ListSessions()
	if err != nil {
		return 0, fmt.Errorf("listing sessions: %w", err)
	}

	for _, sess := range sessions {
		// Only process Gas Town sessions
		if !isGTSession(sess) {
			continue
		}

		// Check if the session is a zombie (tmux alive, agent dead)
		if !t.IsAgentAlive(sess) {
			// Kill the zombie session
			if killErr := t.KillSessionWithProcesses(sess); killErr != nil {
				// Log but continue - other sessions may still need cleanup
				fmt.Printf("  warning: failed to kill orphaned session %s: %v\n", sess, killErr)
				continue
			}
			cleaned++
		}
	}

	return cleaned, nil
}
