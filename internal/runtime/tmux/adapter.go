package tmux

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/execgrace"
	"github.com/gastownhall/gascity/internal/overlay"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// Provider adapts [Tmux] to the [runtime.Provider] interface.
type Provider struct {
	tm       *Tmux
	cfg      Config
	cache    *StateCache
	mu       sync.Mutex
	workDirs map[string]string // session name → workDir (for CopyTo)

	// livenessUnknown and livenessServerDead are set once
	// ObserveLivenessWithError reports unknown or a confirmed-dead server,
	// and cleared only when the cache answers again, so each episode logs
	// once even while outcomes differ per session.
	livenessUnknown    atomic.Bool
	livenessServerDead atomic.Bool
	// logf logs liveness episodes and malformed inventory lines. Nil selects
	// log.Printf.
	logf func(format string, args ...any)
	// inventoryMalformedLog rate-limits the malformed-inventory log.
	inventoryMalformedLog malformedInventoryLog
	// unixListening reports whether a listener is bound to a unix socket
	// path, for ServerConfirmedDead. Nil selects runtime.UnixPathListening.
	unixListening func(path string) (bool, error)
	// heal is program-capture heal's per-pane backoff
	// (program_capture_heal.go).
	heal captureHealBackoff
}

var instanceTokenReader = rand.Reader

// Compile-time check.
var (
	_ runtime.Provider                      = (*Provider)(nil)
	_ runtime.DeadRuntimeSessionChecker     = (*Provider)(nil)
	_ runtime.EnvironmentBatchProvider      = (*Provider)(nil)
	_ runtime.ImmediateNudgeProvider        = (*Provider)(nil)
	_ runtime.InterruptBoundaryWaitProvider = (*Provider)(nil)
	_ runtime.InterruptedTurnResetProvider  = (*Provider)(nil)
	_ runtime.InputClearProvider            = (*Provider)(nil)
	_ runtime.MidSessionDialogDismisser     = (*Provider)(nil)
	_ runtime.BackgroundWorkStopper         = (*Provider)(nil)
	_ runtime.ProcessTableScanner           = (*Provider)(nil)
	_ runtime.ServerLifecycleProvider       = (*Provider)(nil)
	_ runtime.UnattendedSessionStopper      = (*Provider)(nil)
	_ runtime.SessionRosterProvider         = (*Provider)(nil)
	_ runtime.ListingAttestation            = (*Provider)(nil)
	_ runtime.InventoryProvider             = (*Provider)(nil)
	_ runtime.AttachmentObserverWithError   = (*Provider)(nil)
	_ runtime.LivenessObserverWithError     = (*Provider)(nil)
	_ runtime.ServerDeathConfirmer          = (*Provider)(nil)
	_ runtime.SessionObjectKiller           = (*Provider)(nil)
	_ runtime.FreshLivenessObserver         = (*Provider)(nil)
	_ runtime.TurnRunningProvider           = (*Provider)(nil)
	_ runtime.FreshActivityProvider         = (*Provider)(nil)
)

// NewProvider returns a [Provider] backed by a real tmux installation
// with default configuration.
func NewProvider() *Provider {
	return NewProviderWithConfig(DefaultConfig())
}

// NewProviderWithConfig returns a [Provider] with the given configuration.
func NewProviderWithConfig(cfg Config) *Provider {
	tm := NewTmuxWithConfig(cfg)
	ttl := cacheTTLFromEnv()
	p := &Provider{
		tm:       tm,
		cfg:      cfg,
		cache:    NewStateCache(&tmuxFetcher{tm: tm}, ttl),
		workDirs: make(map[string]string),
	}
	// Shadow reads take tap liveness from the cache's last process table,
	// never refreshing it.
	tm.shadow.taps = func() programTaps { return tm.snapshotTaps(p.cache.observation().state) }
	return p
}

// Start creates a new detached tmux session and performs a multi-step
// startup sequence to ensure agent readiness. The sequence handles zombie
// detection, command launch verification, permission warning dismissal,
// and runtime readiness polling. Steps are conditional on Config fields;
// an agent with no startup hints gets fire-and-forget.
func (p *Provider) Start(ctx context.Context, name string, cfg runtime.Config) (err error) {
	// A handback belongs to this start alone: cleared before anything can
	// return, and again when the start fails, so its caller takes only the
	// nudge of a start that succeeded.
	p.tm.handbacks.set(name, "")
	defer func() {
		if err != nil {
			p.tm.handbacks.set(name, "")
		}
	}()
	if cfg.FreshOnly {
		// Refuse a held name before any file is staged or pre_start runs.
		if err := refuseHeldName(p.startOps(cfg, true), name); err != nil {
			return err
		}
	}
	cfg.Env, err = ensureInstanceToken(cfg.Env)
	if err != nil {
		return fmt.Errorf("ensuring instance token: %w", err)
	}
	cfg.Env = injectSessionRuntimeHintsEnv(cfg.Env, cfg)

	// Store workDir for CopyTo.
	if cfg.WorkDir != "" {
		p.mu.Lock()
		p.workDirs[name] = cfg.WorkDir
		p.mu.Unlock()
	}

	if err := stageStartFiles(cfg, os.Stderr); err != nil {
		return err
	}

	// Start types into the incarnation it creates, never under a caller's
	// input fence (FI9).
	ctx = withoutInputFence(ctx)
	err = doStartSession(ctx, p.startOps(cfg, true), name, cfg, p.cfg.SetupTimeout)
	if err == nil {
		p.cache.Invalidate()
		return nil
	}
	if errors.Is(err, ErrServerDegraded) {
		return err
	}
	if errors.Is(err, runtime.ErrSessionExists) {
		// The name was already held, so this attempt created nothing of its
		// own to tear down. The held session may postdate the cache's last
		// list, so drop that snapshot.
		p.cache.Invalidate()
		return err
	}
	p.cleanupFailedStart(name, cfg)
	return err
}

func stageStartFiles(cfg runtime.Config, warnings io.Writer) error {
	// Copy overlays and CopyFiles before creating the tmux session.
	// Local provider: files are on the same filesystem.
	// V2 per-provider overlay support: StageProviderOverlayDir copies universal
	// files then flattened per-provider/<provider>/ slots for ProviderOverlayName
	// with ProviderName fallback, plus any InstallAgentHooks entries.
	overlayProviders := runtime.EffectiveOverlayProviderNames(cfg)
	if cfg.WorkDir != "" {
		for _, od := range cfg.PackOverlayDirs {
			if err := runtime.StageProviderOverlayDir(od, cfg.WorkDir, overlayProviders, warnings); err != nil {
				return fmt.Errorf("copying pack overlay %s: %w", od, err)
			}
		}
	}
	// Agent-level overlay (highest priority; merges known settings files, overwrites others).
	if cfg.OverlayDir != "" && cfg.WorkDir != "" {
		if err := runtime.StageProviderOverlayDir(cfg.OverlayDir, cfg.WorkDir, overlayProviders, warnings); err != nil {
			return fmt.Errorf("copying overlay %s: %w", cfg.OverlayDir, err)
		}
	}
	for _, cf := range cfg.CopyFiles {
		dst := cfg.WorkDir
		if cf.RelDst != "" {
			dst = filepath.Join(cfg.WorkDir, cf.RelDst)
		}
		// Skip if src and dst are the same path.
		if absSrc, err := filepath.Abs(cf.Src); err == nil {
			if absDst, err := filepath.Abs(dst); err == nil && absSrc == absDst {
				continue
			}
		}
		_ = overlay.CopyFileOrDir(cf.Src, dst, io.Discard)
	}
	return nil
}

func ensureInstanceToken(env map[string]string) (map[string]string, error) {
	cloned := make(map[string]string, len(env)+1)
	for k, v := range env {
		cloned[k] = v
	}
	if strings.TrimSpace(cloned["GC_INSTANCE_TOKEN"]) == "" {
		token, err := newInstanceToken()
		if err != nil {
			return nil, err
		}
		cloned["GC_INSTANCE_TOKEN"] = token
	}
	// Keep BEADS_HOLDER_TOKEN aligned to GC_INSTANCE_TOKEN. Managed starts set
	// both via session.RuntimeEnv, but this backstop is the unmanaged/legacy path
	// where GC_INSTANCE_TOKEN can be minted (or arrive) without a matching holder
	// token — a divergent or absent holder token is a silent actor-only downgrade
	// the template-inspecting gate cannot see (ownership-fencing DESIGN §2.4).
	cloned["BEADS_HOLDER_TOKEN"] = cloned["GC_INSTANCE_TOKEN"]
	return cloned, nil
}

func injectSessionRuntimeHintsEnv(env map[string]string, cfg runtime.Config) map[string]string {
	cloned := make(map[string]string, len(env)+1)
	for k, v := range env {
		cloned[k] = v
	}
	if provider := strings.TrimSpace(cfg.ProviderName); provider != "" && strings.TrimSpace(cloned["GC_PROVIDER"]) == "" {
		cloned["GC_PROVIDER"] = provider
	}
	if prompt := strings.TrimSpace(cfg.ReadyPromptPrefix); prompt != "" {
		cloned[sessionReadyPromptEnvKey] = cfg.ReadyPromptPrefix
	} else {
		delete(cloned, sessionReadyPromptEnvKey)
	}
	// Publish ProcessNames into the session env so later liveness observation
	// can distinguish a live pane shell from a live agent process. Sessions
	// without ProcessNames keep pane-only liveness for conformance tests and
	// ad-hoc invocations.
	if names := joinNonEmpty(cfg.ProcessNames, ","); names != "" && strings.TrimSpace(cloned[gtProcessNamesEnvKey]) == "" {
		cloned[gtProcessNamesEnvKey] = names
	}
	return cloned
}

// joinNonEmpty joins trimmed non-empty entries with sep; returns "" if none.
func joinNonEmpty(parts []string, sep string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

const gtProcessNamesEnvKey = "GT_PROCESS_NAMES"

func newInstanceToken() (string, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(instanceTokenReader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// cleanupFailedStart tears down the session of a Start that failed after this
// attempt created it. Call it only then, never for a refusal of a name that was
// already held: the GC_INSTANCE_TOKEN fence it relies on is per bead, so a
// session another attempt at the same bead started under that name carries the
// same token and would read as this attempt's own.
func (p *Provider) cleanupFailedStart(name string, cfg runtime.Config) {
	instanceToken := strings.TrimSpace(cfg.Env["GC_INSTANCE_TOKEN"])
	if instanceToken == "" {
		// Best-effort safety guard: only managed session starts carry the
		// instance token we can use to prove ownership before killing by name.
		return
	}
	liveToken, err := p.tm.GetEnvironment(name, "GC_INSTANCE_TOKEN")
	if err != nil {
		return
	}
	if strings.TrimSpace(liveToken) != instanceToken {
		return
	}
	if err := p.tm.KillSessionWithProcesses(name); err == nil {
		p.cache.Invalidate()
	}
}

// RunLive re-applies session_live commands to a running session.
// Called by the reconciler when only session_live config has changed.
func (p *Provider) RunLive(name string, cfg runtime.Config) error {
	runSessionLive(context.Background(), p.startOps(cfg, false), name, cfg, os.Stderr, p.cfg.SetupTimeout)
	return nil
}

// Relaunch re-launches the agent inside an already-provisioned (warm) tmux
// session without re-creating it: the box, its session environment, and any
// staged overlay/copy files are left intact; only the agent command is respawned
// (respawn-pane -k), the MouseOn options applied as Start applies them, and the
// post-launch orchestration re-run. This is the
// agent-half of the runtime/transport un-weld (B1) — it lets the reconciler apply
// a launch-only config change without the full reprovision a Stop+Start forces.
// Unlike Start it does NOT regenerate the instance token, re-inject env hints, or
// re-stage files (those are provision-half and unchanged on a launch-only change),
// and on failure it leaves the warm box in place rather than tearing it down.
func (p *Provider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	// The runtime dir is what makes the startup-nudge and start-crash
	// diagnostics reachable. Relaunch and RunLive passed "" here, so an
	// unconfirmed startup nudge on this path was suppressed by
	// launchOrchestration and then recorded nowhere: success returned with
	// neither confirmed delivery nor the durable evidence that suppression
	// is predicated on.
	// Like Start, never under a caller's input fence (FI9).
	p.tm.handbacks.set(name, "")
	if err := doRelaunchSession(withoutInputFence(ctx), p.startOps(cfg, false), name, cfg, p.cfg.SetupTimeout); err != nil {
		p.tm.handbacks.set(name, "")
		return err
	}
	p.cache.Invalidate()
	return nil
}

// Stop destroys the named session and kills its entire process tree.
// Returns nil if a responsive server reports no such session (idempotent).
// A missing server is an uncertain inventory observation, not a certified
// absence, so its error (wrapping ErrNoServer) reaches the caller; teardown
// callers that only need the session gone absorb it through
// runtime.StopForCleanup.
// Invalidates the state cache after a successful stop so subsequent
// IsRunning calls see the updated state immediately.
func (p *Provider) Stop(name string) error {
	p.tm.CloseHiddenAttachClient(name)
	// Exclude the calling process from the kill set. When `gc session close`
	// runs from inside the pane it is tearing down (the self-close path), the
	// caller is a descendant of the pane leader; without exclusion it would be
	// SIGTERMed mid-cleanup, leaving the agent alive and the bead un-closed.
	// Excluding a caller that lives outside the pane is a harmless no-op.
	err := p.tm.KillSessionWithProcessesExcluding(name, []string{strconv.Itoa(os.Getpid())})
	if err != nil && errors.Is(err, ErrSessionNotFound) {
		return nil // idempotent
	}
	if err == nil {
		// Immediately remove from cache so IsRunning reflects the kill
		// without waiting for an async refresh cycle.
		p.cache.EvictSession(name)
	}
	return err
}

// Interrupt sends Ctrl-C to the named tmux session.
// Best-effort: returns nil if the session doesn't exist.
func (p *Provider) Interrupt(name string) error {
	return p.interrupt(context.Background(), name)
}

// interrupt is Interrupt under ctx. Inside a fenced operation a missing
// session or server is reported (paneGuard.gone), never absorbed.
func (p *Provider) interrupt(ctx context.Context, name string) error {
	if p.tm.shadowing() {
		p.tm.shadowNoteInterrupt(name)
	} else {
		p.tm.noteProgramInterrupt(name)
	}
	if p.tm.isClaudeTarget(name) {
		handled, err := p.tm.cancelClaudeApproval(ctx, name)
		if handled {
			return err
		}
		if err != nil {
			logf := p.logf
			if logf == nil {
				logf = log.Printf
			}
			logf("tmux: interrupting %q with Ctrl-C without knowing whether a permission prompt is up: %v", name, err)
		}
	}
	if p.tm.requiresHiddenAttachedInterrupt(name) && !p.tm.IsSessionAttached(name) {
		if err := p.tm.ensureHiddenAttachedClient(name); err != nil {
			return fmt.Errorf("preparing detached interrupt: %w", err)
		}
	}
	if used, err := p.tm.sendHiddenAttachedKeys(ctx, name, "C-c"); used {
		if err != nil {
			return err
		}
		return nil
	}
	// Ctrl-C the agent pane: sent to the active pane it would interrupt
	// whatever a human is running in another window or split.
	target, err := p.tm.agentPaneTarget(name)
	if err == nil {
		err = p.tm.sendKeysRawCtx(ctx, target, "C-c")
	}
	if err != nil && (errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer)) {
		return absorbGone(ctx, err)
	}
	return err
}

// absorbGone is the best-effort answer to a session or server that is gone:
// nil outside a fenced operation, and inside one what its guard reports.
func absorbGone(ctx context.Context, err error) error {
	if g := paneGuardFrom(ctx); g != nil {
		return g.gone(err)
	}
	return nil
}

// IsRunning reports whether the named session has a live (non-dead) pane.
// Uses a short-lived cache (default 2s TTL) backed by a single
// `tmux list-panes -a` call instead of per-session HasSession + IsPaneDead
// subprocess calls. Sessions with remain-on-exit corpses (pane_dead=1)
// are correctly excluded. A live pane can still be a zombie shell; use
// ObserveLiveness or ProcessAlive when agent-process liveness matters.
func (p *Provider) IsRunning(name string) bool {
	return p.cache.IsRunning(name)
}

// IsDeadRuntimeSession reports whether a visible tmux session is a
// remain-on-exit corpse with no live panes.
func (p *Provider) IsDeadRuntimeSession(name string) (bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, nil
	}
	dead, err := p.tm.sessionPanesDead(name)
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return false, nil
		}
		return false, err
	}
	return dead, nil
}

// IsAttached reports whether a user terminal is connected to the named session.
//
// Served from the same short-lived fleet snapshot as IsRunning (one
// `tmux list-panes -a`), not a `display-message` fork per session: a reconcile
// pass probes attachment for every session it tracks, so the per-session form
// cost one tmux process per session per pass. A session missing from the
// snapshot falls back to the direct read.
//
// Only this boolean read is served from the snapshot. [Provider.IsAttachedWithError],
// the error-aware probe that destructive-action gates use, deliberately keeps
// its direct per-session `display-message` so those gates never act on a
// cached answer.
func (p *Provider) IsAttached(name string) bool {
	if attached, ok := p.cache.SessionAttached(name); ok {
		return attached
	}
	return p.tm.IsSessionAttached(name)
}

// IsAttachedWithError reports whether a user terminal is connected to the
// named session, separating "no client" from "could not tell". See
// [Tmux.SessionAttachedWithError] for the error mapping.
func (p *Provider) IsAttachedWithError(name string) (bool, error) {
	return p.tm.SessionAttachedWithError(name)
}

// ProcessAlive reports whether the named session has a live agent
// process matching one of the given names in its process tree.
// Returns true if processNames is empty (no check possible).
func (p *Provider) ProcessAlive(name string, processNames []string) bool {
	processNames = nonEmptyProcessNames(processNames)
	if len(processNames) == 0 {
		return true
	}
	return p.cache.ProcessAlive(name, processNames)
}

// FindRuntimesBySessionID implements [runtime.ProcessTableScanner].
func (p *Provider) FindRuntimesBySessionID(id string) ([]runtime.LiveRuntime, error) {
	found, scanErr := proctable.ScanBySessionID(id)
	if len(found) == 0 {
		// Nothing to classify: tracking can only mark entries already in found,
		// so skip the tmux round-trips (a list plus a meta read per session).
		return found, scanErr
	}
	running, listErr := p.ListRunning("")
	if runtime.IsRuntimeServerAbsent(listErr) {
		// No tmux server means no session can be gc-tracked, so every scanned
		// root is provably untracked. Treating this as a scan failure refused
		// the first start of every city (and every start after the server
		// exits), because nothing would ever start the server.
		running, listErr = nil, nil
	}
	if listErr != nil {
		// Fail CLOSED: without the live-session list we cannot prove which
		// scanned roots are gc-tracked, so none is marked tracked. Marking
		// them all tracked would tell killExistingOrphans to skip every one,
		// and an escaped old process for this exact session would survive
		// alongside its replacement. A pane of this provider's socket that
		// the failed listing cannot show is still marked LiveUnlisted
		// (markLiveUnlisted), so killExistingOrphans refuses the start on it
		// rather than killing it; the other roots are terminated, and
		// KillByPID confirms their death by PID and start-time identity.
		return found, errors.Join(scanErr, fmt.Errorf("tmux list running: %w", listErr), p.markLiveUnlisted(found))
	}

	// A session whose GC_SESSION_ID cannot be read may track any root, so the
	// failure is returned with the results: a caller that reaps on IsTracked
	// false must treat this scan's tracking as unknown. A session that ended
	// after the listing tracks nothing.
	tracked := make(map[string]string)
	var metaErrs []error
	for _, name := range running {
		sessionID, err := p.GetMeta(name, "GC_SESSION_ID")
		switch {
		case err == nil && strings.TrimSpace(sessionID) != "":
			tracked[sessionID] = name
		case err != nil && !errors.Is(err, runtime.ErrSessionNotFound):
			metaErrs = append(metaErrs, fmt.Errorf("tmux tracking: %w", err))
		}
	}
	for i := range found {
		if name, ok := tracked[found[i].SessionID]; ok {
			found[i].IsTracked = true
			found[i].ProviderName = name
		}
	}
	return found, errors.Join(append([]error{scanErr, p.markLiveUnlisted(found)}, metaErrs...)...)
}

// markLiveUnlisted sets LiveUnlisted on each untracked root whose parent is
// tmux, unless the root's TMUX variable proves that parent is a server bound
// to another socket. tmux sets TMUX to "<socket path>,<server pid>,<session
// index>" in every pane it spawns, so a pane names its own server. A pane of
// this provider's socket name, in any socket directory (one under another
// TMUX_TMPDIR, which this process cannot reach), is set, and so is a root
// whose TMUX is absent, malformed, names another server pid or cannot be
// read: nothing then proves it is not this provider's. A pane of a server an
// agent started on a socket of its own is not set, so a start terminates it
// as an orphan. It returns the errors of the reads, each one root's own
// (proctable.EntryError): a root it cannot read leaves the scan's tracking
// standing.
func (p *Provider) markLiveUnlisted(found []runtime.LiveRuntime) error {
	socketName := p.tm.socketLabel()
	var errs []error
	for i := range found {
		root := &found[i]
		if root.IsTracked || !root.ParentIsProviderInfrastructure {
			continue
		}
		value, err := proctable.ProcessEnvValue(root.PID, "TMUX")
		if err != nil {
			errs = append(errs, &proctable.EntryError{PID: root.PID, Err: fmt.Errorf("tmux: reading TMUX for PID %d: %w", root.PID, err)})
		}
		root.LiveUnlisted = err != nil || !paneOfOtherSocket(value, root.PPID, socketName)
	}
	return errors.Join(errs...)
}

// paneOfOtherSocket reports whether tmuxEnv, a pane's TMUX variable, proves
// the pane's parent ppid is a tmux server bound to a socket other than the
// -L socket socketName: it names ppid as its server, and an absolute socket
// path that is not socketName in a tmux-<uid> directory.
func paneOfOtherSocket(tmuxEnv string, ppid int, socketName string) bool {
	// The socket path may hold a comma itself, so the fields are cut from
	// the right.
	end := strings.LastIndexByte(tmuxEnv, ',')
	if end < 0 {
		return false
	}
	sep := strings.LastIndexByte(tmuxEnv[:end], ',')
	if sep < 0 {
		return false
	}
	path, serverPID := tmuxEnv[:sep], tmuxEnv[sep+1:end]
	if !filepath.IsAbs(path) {
		return false
	}
	if pid, err := strconv.Atoi(serverPID); err != nil || pid != ppid {
		return false
	}
	tail := string(filepath.Separator) + filepath.Join(fmt.Sprintf("tmux-%d", os.Getuid()), socketName)
	return !strings.HasSuffix(filepath.Clean(path), tail)
}

// TerminateRuntime implements [runtime.ProcessTableScanner].
func (p *Provider) TerminateRuntime(r runtime.LiveRuntime) error {
	if r.PID <= 1 {
		return fmt.Errorf("tmux: invalid PID %d for session %s", r.PID, r.SessionID)
	}
	if err := proctable.KillByPIDIdentity(r.PID, r.StartIdentity); err != nil {
		return fmt.Errorf("tmux: terminate runtime PID %d for session %s: %w", r.PID, r.SessionID, err)
	}
	return nil
}

// ForgetSession removes provider metadata for name without stopping its tmux
// process. Tests use this to simulate an OS-live process orphaned from the
// provider's registry.
func (p *Provider) ForgetSession(name string) {
	_ = p.RemoveMeta(name, "GC_SESSION_ID")
}

// ObserveLiveness reports both pane presence and agent-process presence for a
// tmux session. If processNames is empty, it strictly consults GT_PROCESS_NAMES
// from the session environment; it never falls back to Claude defaults.
func (p *Provider) ObserveLiveness(name string, processNames []string) runtime.Liveness {
	if strings.TrimSpace(name) == "" {
		return runtime.Liveness{}
	}
	// A session the snapshot does not hold running (absent, or a corpse) has
	// no live agent process either, so it answers without reading
	// GT_PROCESS_NAMES: that read forks tmux once per call.
	state := p.cache.currentState()
	if session, ok := state.Sessions[name]; !ok || !session.Running {
		return runtime.Liveness{}
	}
	processNames = nonEmptyProcessNames(processNames)
	if len(processNames) == 0 {
		processNames = p.sessionProcessNames(name)
	}
	if len(processNames) == 0 {
		return runtime.Liveness{Running: true, Alive: true}
	}
	return runtime.Liveness{
		Running: true,
		Alive:   state.processAlive(name, processNames),
	}
}

// ObserveLivenessWithError reports pane and agent-process presence like
// ObserveLiveness, but answers "unknown" (an error wrapping
// [runtime.ErrRuntimeUnavailable] and the refresh error) instead of "absent"
// when the state cache cannot vouch for its snapshot. See
// [classifyCacheObservation] for when it can. The bool paths (IsRunning,
// ObserveLiveness) keep their staleTTL cliff unchanged.
func (p *Provider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	if strings.TrimSpace(name) == "" {
		return runtime.Liveness{}, nil
	}
	obs := p.cache.observe()
	switch classifyCacheObservation(obs, name, p.cache.clock(), p.cache.staleTTL, p.tm.serverConfirmedDead) {
	case cacheAnswerAbsent:
		p.noteLivenessEpisode(livenessOutcomeServerDead, nil)
		return runtime.Liveness{}, nil
	case cacheAnswerUnknown:
		p.noteLivenessEpisode(livenessOutcomeUnknown, obs.lastErr)
		return runtime.Liveness{}, cacheUnknownError(name, obs.lastErr)
	}
	p.noteLivenessEpisode(livenessOutcomeAnswered, nil)
	return p.snapshotLiveness(obs.state, name, processNames), nil
}

// cacheUnknownError is the "unknown" answer for name: an error wrapping
// [runtime.ErrRuntimeUnavailable] and the refresh error.
func cacheUnknownError(name string, lastErr error) error {
	// The message omits the refresh error's text: tmux's "no tmux server
	// running" and exec's "executable file not found" both match
	// runtime.IsSessionGone, which would read "unknown" as "gone".
	errs := []error{runtime.ErrRuntimeUnavailable}
	if lastErr != nil {
		errs = append(errs, lastErr)
	}
	return &quietCauseError{
		msg:  fmt.Sprintf("observing tmux session %q: state cache cannot vouch for it: %v", name, runtime.ErrRuntimeUnavailable),
		errs: errs,
	}
}

// snapshotLiveness answers for name from one published snapshot: absent; a
// corpse, with its session object id and creation time; or a running session
// with both.
func (p *Provider) snapshotLiveness(state runtimeStateSnapshot, name string, processNames []string) runtime.Liveness {
	session, ok := state.Sessions[name]
	if !ok {
		return runtime.Liveness{}
	}
	if !session.Running {
		return runtime.Liveness{Corpse: true, ObjectID: session.ID, ObjectCreated: session.Created}
	}
	processNames = nonEmptyProcessNames(processNames)
	if len(processNames) == 0 {
		processNames = p.sessionProcessNames(name)
	}
	if len(processNames) == 0 {
		return runtime.Liveness{Running: true, Alive: true, ObjectID: session.ID, ObjectCreated: session.Created}
	}
	return runtime.Liveness{Running: true, Alive: state.processAlive(name, processNames), ObjectID: session.ID, ObjectCreated: session.Created}
}

// livenessOutcome is how one ObserveLivenessWithError call answered, for the
// episode log.
type livenessOutcome int

const (
	livenessOutcomeAnswered livenessOutcome = iota
	livenessOutcomeUnknown
	livenessOutcomeServerDead
)

// noteLivenessEpisode logs once on entering "unknown", once on entering
// "server confirmed dead", and once when the cache answers again. A wedged
// server now stops producing actions instead of false deaths, so the episode
// must be visible without a line per probe.
func (p *Provider) noteLivenessEpisode(outcome livenessOutcome, cause error) {
	logf := p.logf
	if logf == nil {
		logf = log.Printf
	}
	switch outcome {
	case livenessOutcomeUnknown:
		if p.livenessUnknown.CompareAndSwap(false, true) {
			logf("tmux liveness: reporting unknown for sessions the state cache cannot vouch for until a state refresh succeeds: %v", cause)
		}
	case livenessOutcomeServerDead:
		if p.livenessServerDead.CompareAndSwap(false, true) {
			logf("tmux liveness: server socket confirmed dead; reporting its sessions absent")
		}
	default:
		wasUnknown := p.livenessUnknown.Swap(false)
		if wasDead := p.livenessServerDead.Swap(false); wasUnknown || wasDead {
			logf("tmux liveness: state cache answering again")
		}
	}
}

func (p *Provider) sessionProcessNames(name string) []string {
	namesRaw, err := p.tm.GetEnvironment(name, gtProcessNamesEnvKey)
	if err != nil {
		return nil
	}
	return nonEmptyProcessNames(strings.Split(namesRaw, ","))
}

func nonEmptyProcessNames(processNames []string) []string {
	out := make([]string, 0, len(processNames))
	for _, name := range processNames {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// Capabilities reports tmux provider capabilities.
// Tmux supports both attachment detection and activity reporting.
func (p *Provider) Capabilities() runtime.ProviderCapabilities {
	return runtime.ProviderCapabilities{
		CanReportAttachment: true,
		CanReportActivity:   true,
	}
}

// SleepCapability reports that tmux supports full idle sleep semantics.
func (p *Provider) SleepCapability(string) runtime.SessionSleepCapability {
	return runtime.SessionSleepCapabilityFull
}

// WaitForIdle waits for the named session to reach an idle prompt.
func (p *Provider) WaitForIdle(ctx context.Context, name string, timeout time.Duration) error {
	return p.tm.WaitForIdle(ctx, name, timeout)
}

// SnapshotIdle reports, in a single non-blocking observation, whether the named
// session is at an idle interactive boundary right now. It implements
// [runtime.IdleSnapshotProvider] by forwarding to [Tmux.SnapshotIdle], so the
// tri-state contract is the leaf's: (false, nil) means the capture contains a
// busy-indicator string, and a pane showing neither that nor the ready prompt
// returns [runtime.ErrIdleIndeterminate].
func (p *Provider) SnapshotIdle(name string) (bool, error) {
	return p.tm.SnapshotIdle(name)
}

// TurnRunning reports, in one look at the named session's agent pane, whether
// its agent is running a turn now. It implements [runtime.TurnRunningProvider]
// by forwarding to [Tmux.TurnRunning].
func (p *Provider) TurnRunning(name string) (bool, error) {
	return p.tm.TurnRunning(name)
}

// ClearInput empties a Claude Code session's input box, waiting up to
// restoreWindow for Claude to restore an interrupted prompt into it. It
// implements [runtime.InputClearProvider].
//
// Under a runtime input fence in ctx (runtime.WithInputFence) every key it
// sends is fenced, and a missing session is reported instead of absorbed.
func (p *Provider) ClearInput(ctx context.Context, name string, restoreWindow time.Duration) error {
	return p.fencedCtx(ctx, name, func(ctx context.Context) error {
		err := p.tm.ClearInput(ctx, name, restoreWindow)
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return absorbGone(ctx, err)
		}
		return err
	})
}

// WaitForInterruptBoundary waits for a provider-native interrupt acknowledgement
// before the next user turn is injected.
func (p *Provider) WaitForInterruptBoundary(ctx context.Context, name string, since time.Time, timeout time.Duration) error {
	return p.tm.WaitForInterruptBoundary(ctx, name, since, timeout)
}

// StopBackgroundWork closes the background terminals or shells a stopped
// Codex or Claude turn left running. It implements
// [runtime.BackgroundWorkStopper]; see [Tmux.StopBackgroundWork].
func (p *Provider) StopBackgroundWork(ctx context.Context, name string) error {
	return p.tm.StopBackgroundWork(ctx, name)
}

// HasBackgroundWork reports whether a Codex or Claude session has background
// terminals or shells running outside its turn. It implements
// [runtime.BackgroundWorkObserver]; see [Tmux.HasBackgroundWork].
func (p *Provider) HasBackgroundWork(name string) (bool, error) {
	return p.tm.HasBackgroundWork(name)
}

// ResetInterruptedTurn discards the just-interrupted Gemini user turn without
// restarting the session.
//
// Under a runtime input fence in ctx every key it sends is fenced.
func (p *Provider) ResetInterruptedTurn(ctx context.Context, name string) error {
	return p.fencedCtx(ctx, name, func(ctx context.Context) error {
		return p.resetInterruptedTurn(ctx, name)
	})
}

func (p *Provider) resetInterruptedTurn(ctx context.Context, name string) error {
	if p.tm.requiresHiddenAttachedInterrupt(name) && !p.tm.IsSessionAttached(name) {
		if err := p.tm.ensureHiddenAttachedClient(name); err != nil {
			return fmt.Errorf("preparing detached gemini rewind: %w", err)
		}
	}
	// Input runs under ctx only inside a fenced operation; unfenced it runs
	// under Background, as it always has (FI7). ctx bounds the waits.
	in := inputCtx(ctx)
	if err := p.nudgeNow(in, name, runtime.TextContent("/rewind")); err != nil {
		return fmt.Errorf("opening gemini rewind: %w", err)
	}
	if err := p.waitForPane(ctx, name, geminiRewindDialogVisible); err != nil {
		return fmt.Errorf("waiting for gemini rewind picker: %w", err)
	}
	if err := p.sendKeys(in, name, "Up"); err != nil {
		return fmt.Errorf("selecting interrupted gemini turn: %w", err)
	}
	if err := sleepWithContext(ctx, 100*time.Millisecond); err != nil {
		return err
	}
	if err := p.sendKeys(in, name, "Enter"); err != nil {
		return fmt.Errorf("opening gemini rewind confirmation: %w", err)
	}
	if err := p.waitForPane(ctx, name, geminiRewindConfirmationVisible); err != nil {
		return fmt.Errorf("waiting for gemini rewind confirmation: %w", err)
	}
	pane, err := p.tm.CapturePane(name, 80)
	if err != nil {
		return fmt.Errorf("capturing gemini rewind confirmation: %w", err)
	}
	if !strings.Contains(pane, "No code changes to revert.") {
		if err := p.sendKeys(in, name, "Down"); err != nil {
			return fmt.Errorf("choosing gemini rewind-only action: %w", err)
		}
		if err := sleepWithContext(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	if err := p.sendKeys(in, name, "Enter"); err != nil {
		return fmt.Errorf("confirming gemini rewind: %w", err)
	}
	if err := p.waitForPane(ctx, name, geminiRewindComplete); err != nil {
		return fmt.Errorf("waiting for gemini rewind completion: %w", err)
	}
	if err := p.tm.WaitForIdle(ctx, name, 10*time.Second); err != nil {
		return fmt.Errorf("waiting for gemini prompt after rewind: %w", err)
	}
	return nil
}

// DismissKnownDialogs best-effort clears known trust/permissions dialogs on a
// running session using a bounded timeout.
// Under a runtime input fence in ctx every key it sends is fenced.
func (p *Provider) DismissKnownDialogs(ctx context.Context, name string, timeout time.Duration) error {
	return p.fencedCtx(ctx, name, func(ctx context.Context) error {
		return p.tm.DismissKnownDialogs(ctx, name, timeout)
	})
}

// DismissMidSessionDialog implements [runtime.MidSessionDialogDismisser]: it
// clears a known blocking mid-session dialog on the session's agent pane
// under the session's nudge lock, as a nudge clears one before its idle wait.
// Under a runtime input fence in ctx every key it sends is fenced. A screen
// with no such dialog costs one capture and no fence check, so a caller may
// ask on every look at an idle session.
func (p *Provider) DismissMidSessionDialog(ctx context.Context, name string) (bool, error) {
	if showing, err := p.tm.midSessionDialogShowing(name); err != nil || !showing {
		return false, err
	}
	dismissed := false
	err := p.fencedCtx(ctx, name, func(ctx context.Context) error {
		var err error
		dismissed, err = p.tm.dismissMidSessionDialogLocked(ctx, name)
		return err
	})
	return dismissed && err == nil, err
}

// Nudge sends a message to the named session to wake or redirect the agent.
// By default, waits for the agent to be idle before sending (wait-idle mode)
// to avoid interrupting active tool calls. A blocking mid-session dialog the
// nudge dismisses anyway (such as the session-limit chooser, which never
// reads idle) is dismissed before that wait. If the agent doesn't become idle
// within NudgeIdleTimeout, sends immediately as a fallback — unless the
// provider's submit keys would interrupt the turn still running there (Codex's
// Escape-led submit): then nothing is typed and the error wraps
// [runtime.ErrSessionBusy], so the caller defers instead of aborting the turn.
// Delegates to [Tmux.NudgeSession] which handles per-session locking,
// multi-pane resolution, retry with backoff, and SIGWINCH wake.
// Best-effort: returns nil if the session doesn't exist.
func (p *Provider) Nudge(name string, content []runtime.ContentBlock) error {
	return p.nudge(context.Background(), name, content)
}

// nudge is Nudge under ctx, which bounds its idle wait.
func (p *Provider) nudge(ctx context.Context, name string, content []runtime.ContentBlock) error {
	// Wait for the agent to be idle before sending, unless disabled.
	// This prevents interrupting active tool calls — the prompt is visible
	// in scrollback during inter-tool-call gaps, so immediate send-keys
	// would inject text mid-execution. See upstream dfd945e9/6bc898ce.
	if idleTimeout := p.tm.cfg.NudgeIdleTimeout; idleTimeout > 0 {
		// A pending permission prompt does not turn idle on its own, and
		// NudgeNow refuses it anyway: refuse it now, not after the whole wait.
		if err := p.tm.checkNoApprovalPrompt(name); errors.Is(err, runtime.ErrPendingInteraction) {
			return err
		}
		// Nor does a blocking mid-session dialog, which the nudge clears
		// before its text anyway: clear it now, not after the whole wait.
		p.tm.dismissMidSessionDialogBeforeIdleWait(ctx, name)
		// Best-effort wait — if it fails (session gone, timeout), proceed
		// with the nudge anyway. The message may arrive during active work,
		// but Claude's cooperative queue will handle it at the next turn.
		if err := p.tm.WaitForIdle(ctx, name, idleTimeout); err != nil {
			// Not idle within the window. A mid-session Codex/GPT model-switch
			// modal ("approaching rate limits — switch model?") blocks input and
			// would otherwise hang the session; dismiss it (keep current model,
			// no downgrade) so the nudge can land. No-op if the modal is absent,
			// so this never disturbs a genuinely busy pane.
			p.tm.dismissModelSwitchModalIfPresentCtx(ctx, name)
		}
	}
	// Sending anyway is safe only where the submit keys cannot cut the turn
	// short. With the wait disabled the same look is taken once.
	if err := p.tm.refuseInterruptingSubmitWhileBusy(name); err != nil {
		return err
	}
	return p.nudgeNow(ctx, name, content)
}

// NudgeNow sends a message immediately without performing a wait-idle check.
func (p *Provider) NudgeNow(name string, content []runtime.ContentBlock) error {
	return p.nudgeNow(context.Background(), name, content)
}

// nudgeNow is NudgeNow under ctx. Inside a fenced operation a missing
// session or server is reported, never absorbed.
func (p *Provider) nudgeNow(ctx context.Context, name string, content []runtime.ContentBlock) error {
	var parts []string
	for _, b := range content {
		switch b.Type {
		case "file_path":
			if b.Path != "" {
				base := filepath.Base(b.Path)
				if _, err := os.Stat(b.Path); err != nil {
					parts = append(parts, "[File not found: ./"+base+"]")
				} else if err := p.CopyTo(name, b.Path, base); err != nil {
					parts = append(parts, "[File staging failed: ./"+base+": "+err.Error()+"]")
				} else {
					parts = append(parts, "[File staged: ./"+base+"]")
				}
			}
		default: // "text"
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
	}
	message := strings.Join(parts, "\n")
	if message == "" {
		return nil
	}

	// Never type into a pending permission prompt: Enter would pick the
	// highlighted option ("Yes") and digits would pick others (#2892).
	if err := p.tm.checkNoApprovalPrompt(name); err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return absorbGone(ctx, err)
		}
		if errors.Is(err, runtime.ErrPendingInteraction) {
			return err
		}
		return fmt.Errorf("checking %q for a pending permission prompt before sending text: %w", name, err)
	}

	if used, err := p.tm.sendHiddenAttachedText(ctx, name, message); used {
		if err != nil {
			return err
		}
		return nil
	}

	err := p.tm.nudgeSessionCtx(ctx, name, message)
	if err != nil && (errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer)) {
		return absorbGone(ctx, err)
	}
	return err
}

// restartRequestedOption is GC_RESTART_REQUESTED's mirror as a session user
// option, which the batched inventory reads in its one list-panes
// (#{@GC_RESTART_REQUESTED}, CONTRACT v5.10q C7a-2b). The environment stays
// the copy GetMeta reads.
const restartRequestedOption = "@GC_RESTART_REQUESTED"

// SetMeta stores a key-value pair in the named session's tmux environment,
// and the restart marker in its user-option mirror too.
func (p *Provider) SetMeta(name, key, value string) error {
	if err := p.tm.SetEnvironment(name, key, value); err != nil || key != "GC_RESTART_REQUESTED" {
		return err
	}
	_, err := p.tm.run("set-option", "-t", paneTarget(name), restartRequestedOption, value)
	return err
}

// GetMeta retrieves a value from the named session's tmux environment.
// Returns ("", nil) only when the session answered that the key is not set.
// A missing session wraps [runtime.ErrSessionNotFound]; any other failure
// (no server, timeout, unparsable answer) wraps [runtime.ErrRuntimeUnavailable],
// so a failed read is never mistaken for "unset".
func (p *Provider) GetMeta(name, key string) (string, error) {
	val, err := p.tm.GetEnvironment(name, key)
	switch {
	case err == nil:
		return val, nil
	case errors.Is(err, errEnvUnset):
		return "", nil
	case errors.Is(err, ErrSessionNotFound):
		return "", fmt.Errorf("reading %s from session %q: %w: %w", key, name, runtime.ErrSessionNotFound, err)
	default:
		return "", fmt.Errorf("reading %s from session %q: %w: %w", key, name, runtime.ErrRuntimeUnavailable, err)
	}
}

const unattendedSessionCensusFormat = "#{session_id}\t#{session_name}\t#{window_id}\t#{pane_id}\t#{session_attached}\t#{pane_in_mode}\t#{window_linked}"

type unattendedSessionCensus struct {
	sessionID       string
	attachedClients int
	copyModePanes   int
	linkedWindows   map[string]struct{}
	paneIdentities  map[string]struct{}
	paneIDs         []string
}

// StopUnattendedSession stops the exact tmux session incarnation only after
// proving that it is unattended. It closes only this provider's hidden client,
// then carries the second census's stable session ID through process lookup and
// kill so a replacement cannot be stopped by name after certification.
func (p *Provider) StopUnattendedSession(name, expectedToken string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("stopping unattended tmux session: invalid session name %q", name)
	}
	if expectedToken == "" || strings.TrimSpace(expectedToken) != expectedToken {
		return fmt.Errorf("stopping unattended tmux session %q: expected instance token is empty or malformed", name)
	}

	p.tm.CloseHiddenAttachClient(name)
	before, err := p.unattendedSessionCensus(name)
	if err != nil {
		return err
	}
	actualToken, err := p.tm.GetEnvironment("="+name, "GC_INSTANCE_TOKEN")
	if err != nil {
		return fmt.Errorf("stopping unattended tmux session %q: reading exact instance token: %w", name, err)
	}
	if actualToken == "" || actualToken != expectedToken {
		return fmt.Errorf("stopping unattended tmux session %q: instance token mismatch", name)
	}
	after, err := p.unattendedSessionCensus(name)
	if err != nil {
		return err
	}
	if before.sessionID != after.sessionID {
		return fmt.Errorf("stopping unattended tmux session %q: session identity changed from %q to %q", name, before.sessionID, after.sessionID)
	}
	if !sameUnattendedPaneIdentities(before.paneIdentities, after.paneIdentities) {
		return fmt.Errorf("stopping unattended tmux session %q: window/pane identity changed between censuses", name)
	}
	if before.attachedClients != 0 || after.attachedClients != 0 {
		return fmt.Errorf("stopping unattended tmux session %q: attached clients observed before=%d after=%d", name, before.attachedClients, after.attachedClients)
	}
	if before.copyModePanes != 0 || after.copyModePanes != 0 {
		return fmt.Errorf("stopping unattended tmux session %q: copy-mode panes observed before=%d after=%d", name, before.copyModePanes, after.copyModePanes)
	}
	if len(before.linkedWindows) != 0 || len(after.linkedWindows) != 0 {
		return fmt.Errorf("stopping unattended tmux session %q: linked windows observed before=%d after=%d", name, len(before.linkedWindows), len(after.linkedWindows))
	}
	if err := p.tm.KillSessionWithCertifiedPaneProcessesExcluding(after.sessionID, after.paneIDs, []string{strconv.Itoa(os.Getpid())}); err != nil {
		return fmt.Errorf("stopping unattended tmux session %q by certified ID %q: %w", name, after.sessionID, err)
	}
	p.cache.EvictSession(name)
	return nil
}

func (p *Provider) unattendedSessionCensus(name string) (unattendedSessionCensus, error) {
	out, err := p.tm.run("list-panes", "-s", "-t", "="+name, "-F", unattendedSessionCensusFormat)
	if err != nil {
		return unattendedSessionCensus{}, fmt.Errorf("stopping unattended tmux session %q: listing exact panes: %w", name, err)
	}
	return parseUnattendedSessionCensus(name, out)
}

func parseUnattendedSessionCensus(name, output string) (unattendedSessionCensus, error) {
	census := unattendedSessionCensus{
		linkedWindows:  make(map[string]struct{}),
		paneIdentities: make(map[string]struct{}),
	}
	seenPanes := make(map[string]struct{})
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) == 1 && strings.TrimSpace(lines[0]) == "" {
		return census, fmt.Errorf("stopping unattended tmux session %q: empty pane census", name)
	}
	for index, line := range lines {
		if err := census.absorbRow(name, index, line, seenPanes); err != nil {
			return census, err
		}
	}
	return census, nil
}

// absorbRow folds one pane-census row into the census, returning the first
// inconsistency that makes the census untrustworthy. index is the zero-based
// row number: it names the row in error messages and anchors the session-wide
// attachment count to the first row, which every later row must agree with.
// seenPanes carries duplicate detection across rows.
func (census *unattendedSessionCensus) absorbRow(name string, index int, line string, seenPanes map[string]struct{}) error {
	fields := strings.Split(line, "\t")
	if len(fields) != 7 {
		return fmt.Errorf("stopping unattended tmux session %q: malformed pane census row %d", name, index+1)
	}
	sessionID, sessionName, windowID, paneID := fields[0], fields[1], fields[2], fields[3]
	if !wellFormedTmuxID(sessionID, '$') || !wellFormedTmuxID(windowID, '@') || !wellFormedTmuxID(paneID, '%') {
		return fmt.Errorf("stopping unattended tmux session %q: malformed identity in pane census row %d", name, index+1)
	}
	if sessionName != name {
		return fmt.Errorf("stopping unattended tmux session %q: census row %d names session %q", name, index+1, sessionName)
	}
	if census.sessionID == "" {
		census.sessionID = sessionID
	} else if census.sessionID != sessionID {
		return fmt.Errorf("stopping unattended tmux session %q: mixed session identities in pane census", name)
	}
	if _, duplicate := seenPanes[paneID]; duplicate {
		return fmt.Errorf("stopping unattended tmux session %q: duplicate pane %q in census", name, paneID)
	}
	seenPanes[paneID] = struct{}{}
	census.paneIdentities[windowID+"\t"+paneID] = struct{}{}
	census.paneIDs = append(census.paneIDs, paneID)

	attached, err := parseNonnegativeTmuxCount(fields[4])
	if err != nil {
		return fmt.Errorf("stopping unattended tmux session %q: malformed attachment count in pane census row %d", name, index+1)
	}
	if index == 0 {
		census.attachedClients = attached
	} else if census.attachedClients != attached {
		return fmt.Errorf("stopping unattended tmux session %q: inconsistent attachment counts in pane census", name)
	}
	inMode, err := parseNonnegativeTmuxCount(fields[5])
	if err != nil {
		return fmt.Errorf("stopping unattended tmux session %q: malformed copy-mode count in pane census row %d", name, index+1)
	}
	if inMode > 0 {
		census.copyModePanes++
	}
	linked, err := parseNonnegativeTmuxCount(fields[6])
	if err != nil {
		return fmt.Errorf("stopping unattended tmux session %q: malformed linked-window count in pane census row %d", name, index+1)
	}
	if linked > 0 {
		census.linkedWindows[windowID] = struct{}{}
	}
	return nil
}

func sameUnattendedPaneIdentities(left, right map[string]struct{}) bool {
	if len(left) != len(right) {
		return false
	}
	for identity := range left {
		if _, ok := right[identity]; !ok {
			return false
		}
	}
	return true
}

func wellFormedTmuxID(value string, prefix byte) bool {
	if len(value) < 2 || value[0] != prefix {
		return false
	}
	for i := 1; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func parseNonnegativeTmuxCount(value string) (int, error) {
	if value == "" {
		return 0, fmt.Errorf("empty count")
	}
	for i := range value {
		if value[i] < '0' || value[i] > '9' {
			return 0, fmt.Errorf("non-decimal count %q", value)
		}
	}
	return strconv.Atoi(value)
}

// RemoveMeta removes a key from the named session's tmux environment.
func (p *Provider) RemoveMeta(name, key string) error {
	if err := p.tm.RemoveEnvironment(name, key); err != nil || key != "GC_RESTART_REQUESTED" {
		return err
	}
	_, err := p.tm.run("set-option", "-t", paneTarget(name), "-u", restartRequestedOption)
	return err
}

// Peek captures the last N lines of output from the named session.
// If lines <= 0, captures all available scrollback.
func (p *Provider) Peek(name string, lines int) (string, error) {
	if lines <= 0 {
		return p.tm.CapturePaneAll(name)
	}
	return p.tm.CapturePane(name, lines)
}

// ListRunning returns all tmux session names matching the given prefix.
//
// A totally unreachable tmux server (ErrNoServer) is reported as a
// [runtime.PartialListError] with a nil names slice rather than an empty
// success: a single-tmux outage is a failed observation, not proof that zero
// sessions exist. This activates the reconciler-facing IsPartialListError
// guards (pool on_death, provider swap, shutdown listing, orphan cleanup) so a
// brief server blip defers destructive action instead of tearing down healthy
// sessions. It mirrors the multi-backend degraded-but-usable signal that
// [runtime.MergeBackendListResults] produces for composite providers, and is
// the ListRunning-side analog of the StateCache liveness fix in #4082.
//
// The error also sets [runtime.PartialListError.ServerAbsent] so callers
// holding independent proof of death (for example a session bead created
// before the host booted) can distinguish "no server at all" from a server
// that answered partially, without weakening the fail-safe for either.
func (p *Provider) ListRunning(prefix string) ([]string, error) {
	all, err := p.tm.listSessionNames()
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return nil, &runtime.PartialListError{Err: fmt.Errorf("tmux server unreachable: %w", err), ServerAbsent: true}
		}
		return nil, err
	}
	var matched []string
	for _, name := range all {
		if strings.HasPrefix(name, prefix) {
			matched = append(matched, name)
		}
	}
	return matched, nil
}

// ListRunningComplete implements [runtime.ListingAttestation]. An error-free
// ListRunning means the server answered list-sessions, which names every
// session it holds (remain-on-exit corpses included); an absent server is
// reported as a [runtime.PartialListError], never as an empty list.
func (p *Provider) ListRunningComplete() bool { return true }

// RuntimeInventory implements [runtime.InventoryProvider] with one
// batched pane read. Delegates to [Tmux.listRuntimeInventory], and logs
// malformed lines (see noteInventoryFaults). While the program-status switch
// is not off, each entry's Program is its agent pane's reading, the tap's
// liveness taken from the state cache's process table. The switch is read
// once per pass: rows listed without capture fields are never judged under a
// switch published while they were read.
func (p *Provider) RuntimeInventory(ctx context.Context) (map[string]runtime.InventoryEntry, error) {
	mode := p.tm.programStatusMode()
	entries, panes, faults, err := p.tm.listRuntimeInventory(ctx, mode != runtime.ProgramStatusOff)
	if len(faults.lines) > 0 || err == nil {
		p.noteInventoryFaults(faults)
	}
	if err == nil && mode != runtime.ProgramStatusOff && len(entries) > 0 {
		p.judgeInventoryPrograms(mode, entries, panes)
	}
	return entries, err
}

// inventoryMalformedLogEvery bounds the malformed-inventory log to one line
// per interval; the lane reads the inventory every patrol.
const inventoryMalformedLogEvery = 10 * time.Minute

// malformedInventoryLog rate-limits the malformed-inventory log.
type malformedInventoryLog struct {
	mu         sync.Mutex
	at         time.Time // last malformed line logged
	suppressed int       // reads with malformed lines since at, not logged
	faulted    bool      // the last parsed read had a malformed line
}

// noteInventoryFaults logs a parsed read's malformed lines at most once per
// inventoryMalformedLogEvery, counting the reads it skips toward the next
// line, and logs once when a read parses clean again.
func (p *Provider) noteInventoryFaults(faults inventoryFaults) {
	l := &p.inventoryMalformedLog
	faulted := len(faults.lines) > 0
	l.mu.Lock()
	now, since, suppressed, wasFaulted := time.Now(), l.at, l.suppressed, l.faulted
	l.faulted = faulted
	switch {
	case !faulted && !wasFaulted:
		l.mu.Unlock()
		return
	case !faulted:
		l.at, l.suppressed = time.Time{}, 0
	case !since.IsZero() && now.Sub(since) < inventoryMalformedLogEvery:
		l.suppressed++
		l.mu.Unlock()
		return
	default:
		l.at, l.suppressed = now, 0
	}
	l.mu.Unlock()

	logf := p.logf
	if logf == nil {
		logf = log.Printf
	}
	var unlogged string
	if suppressed > 0 {
		unlogged = fmt.Sprintf(" (%d unlogged faulted reads since %s)", suppressed, since.Format(time.RFC3339))
	}
	if !faulted {
		logf("tmux inventory: list-panes lines well-formed again%s", unlogged)
		return
	}
	logf("tmux inventory: %d malformed list-panes line(s); omitted sessions %q keep their previous facts until those age out; first line %q%s",
		len(faults.lines), faults.sessions, faults.lines[0], unlogged)
}

// GetLastActivity returns the time of the last I/O activity in the named
// session.
//
// The raw timestamp comes from the same fleet snapshot as IsRunning rather than
// a `list-windows` fork per session, and the poke discount
// ([Tmux.discountedActivity]) is applied to it exactly as
// [Tmux.GetSessionActivity] would. The snapshot carries max(#{window_activity})
// per session — NOT #{session_activity}, which does not advance on detached
// pane I/O. A session missing from the snapshot falls back to the direct read.
func (p *Provider) GetLastActivity(name string) (time.Time, error) {
	if activity, ok := p.cache.SessionActivity(name); ok {
		return p.tm.discountedActivity(name, activity), nil
	}
	return p.tm.GetSessionActivity(name)
}

// FreshActivity returns the time of the last I/O activity in the named
// session, read from its own windows now ([Tmux.GetSessionActivity]: one
// `list-windows`, poke discount applied), never from the fleet snapshot
// GetLastActivity serves for the snapshot's TTL. It implements
// [runtime.FreshActivityProvider].
func (p *Provider) FreshActivity(name string) (time.Time, error) {
	return p.tm.GetSessionActivity(name)
}

// GetAllEnvironment returns all environment variables for a session,
// satisfying [runtime.EnvironmentBatchProvider]. Delegates to
// [Tmux.GetAllEnvironment].
func (p *Provider) GetAllEnvironment(name string) (map[string]string, error) {
	return p.tm.GetAllEnvironment(name)
}

// SessionRoster returns attributes for every session currently known to
// tmux, satisfying [runtime.SessionRosterProvider]. Delegates to
// [Tmux.SessionRoster].
func (p *Provider) SessionRoster() (map[string]runtime.SessionRosterEntry, error) {
	return p.tm.SessionRoster()
}

// ClearScrollback clears the scrollback history of the named session.
// Delegates to [Tmux.ClearHistory].
func (p *Provider) ClearScrollback(name string) error {
	return p.tm.ClearHistory(name)
}

func (p *Provider) waitForPane(ctx context.Context, name string, match func(string) bool) error {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		pane, err := p.tm.CapturePane(name, 80)
		if err == nil && match(pane) {
			return nil
		}
		if err := sleepWithContext(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	return ErrIdleTimeout
}

func geminiRewindDialogVisible(pane string) bool {
	return strings.Contains(pane, "Cancel rewind and stay here") || strings.Contains(pane, "> Rewind")
}

func geminiRewindConfirmationVisible(pane string) bool {
	return strings.Contains(pane, "Confirm Rewind")
}

func geminiRewindComplete(pane string) bool {
	return !strings.Contains(pane, "Confirm Rewind") &&
		!strings.Contains(pane, "Cancel rewind and stay here") &&
		!strings.Contains(pane, "> Rewind") &&
		!strings.Contains(pane, "Rewinding...")
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// SendKeys sends bare keystrokes to the named session. Each key is sent
// as a separate tmux send-keys invocation (e.g., "Enter", "Down", "C-c").
// Best-effort: returns nil if the session doesn't exist.
func (p *Provider) SendKeys(name string, keys ...string) error {
	return p.sendKeys(context.Background(), name, keys...)
}

// sendKeys is SendKeys under ctx. Inside a fenced operation a missing
// session or server is reported, never absorbed.
func (p *Provider) sendKeys(ctx context.Context, name string, keys ...string) error {
	if used, err := p.tm.sendHiddenAttachedKeys(ctx, name, keys...); used {
		if err != nil {
			return err
		}
		return nil
	}
	// Resolve the agent pane once, so every key lands in the same pane.
	target, err := p.tm.agentPaneTarget(name)
	if err != nil && (errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer)) {
		return absorbGone(ctx, err) // best-effort when unfenced
	}
	if err != nil {
		return err
	}
	for _, k := range keys {
		err := p.tm.sendKeysRawCtx(ctx, target, k)
		if err != nil && (errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer)) {
			return absorbGone(ctx, err) // best-effort when unfenced
		}
		if err != nil {
			return err
		}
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
		return nil // unknown session
	}
	if _, err := os.Stat(src); err != nil {
		return nil // src missing
	}
	dst := wd
	if relDst != "" {
		dst = filepath.Join(wd, relDst)
	}
	return overlay.CopyFileOrDir(src, dst, io.Discard)
}

// Attach connects the user's terminal to the named tmux session.
// It returns [runtime.ErrSessionNotFound] when the session is absent,
// including when a configured named socket is missing, so no server can be
// listening on it; an ambiguous socket observation refuses with
// [ErrServerDegraded] instead. It refuses to attach to tmux remain-on-exit
// dead panes with a tmux-specific message-only error. Pane-state query
// failures fall through to tmux attach.
func (p *Provider) Attach(name string) error {
	witness, err := p.tm.captureAttachSocketWitness()
	if errors.Is(err, errNamedSocketMissing) {
		return fmt.Errorf("%w: %w: %s: tmux server not running (attach_witness reason=socket-missing)", runtime.ErrSessionNotFound, ErrSessionNotFound, name)
	}
	if err != nil {
		return fmt.Errorf("checking tmux server before attach: %w", err)
	}
	has, err := p.tm.hasSessionForAttach(name)
	if err != nil {
		return fmt.Errorf("checking tmux session before attach: %w", err)
	}
	if !has {
		if err := p.tm.verifyAttachSocketWitness(witness); err != nil {
			return fmt.Errorf("checking tmux server before attach: %w", err)
		}
		return fmt.Errorf("%w: %w: %s", runtime.ErrSessionNotFound, ErrSessionNotFound, name)
	}
	dead, err := p.tm.isPaneDeadForAttach(name)
	if err == nil && dead {
		return fmt.Errorf("refusing to attach to dead pane for session %q", name)
	}
	args := p.tm.attachCommandArgs(name, witness)
	cmd := exec.Command("tmux", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := p.tm.verifyAttachSocketWitness(witness); err != nil {
		return fmt.Errorf("checking tmux server before attach: %w", err)
	}
	return cmd.Run()
}

// Tmux returns the underlying [Tmux] instance for advanced operations
// that are not part of the [runtime.Provider] interface.
func (p *Provider) Tmux() *Tmux {
	return p.tm
}

// ConfigureServer applies tmux server-level configuration.
func (p *Provider) ConfigureServer() error {
	return p.tm.ConfigureServer()
}

// TeardownServer terminates the tmux server after all sessions are drained.
func (p *Provider) TeardownServer() error {
	return p.tm.TeardownServer()
}

// ---------------------------------------------------------------------------
// Multi-step startup orchestration
// ---------------------------------------------------------------------------

// startOps abstracts tmux operations needed by the startup sequence.
// This enables unit testing without a real tmux server.
type startOps interface {
	createSession(name, workDir, command string, env map[string]string) error
	respawnAgent(name, workDir, command string, env map[string]string) error
	isSessionRunning(name string) bool
	isRuntimeRunning(name string, processNames []string) (bool, error)
	killSession(name string) error
	waitForCommand(ctx context.Context, name string, timeout time.Duration) error
	acceptStartupDialogs(ctx context.Context, name string) error
	waitForReady(ctx context.Context, name string, rc *RuntimeConfig, timeout time.Duration) error
	hasSession(name string) (bool, error)
	capturePane(name string, lines int) (string, error)
	paneDeadInfo(name string) (status, signal string)
	recordStartCrash(name, paneContent, status, signal string) string
	recordUnconfirmedNudge(name, message string, cause error) string
	sendKeys(name, text string) error
	paneBusy(name string) (bool, error)
	setRemainOnExit(name string) error
	disableMouseAndActivity(name string) error
	applyMouseMode(name string, mouseOn bool) error
	runSetupCommand(ctx context.Context, cmd string, env map[string]string, timeout time.Duration) error
}

// tmuxStartOps adapts [*Tmux] to the [startOps] interface. runtimeDir is the
// city runtime root under which start-crash diagnostics are persisted; empty
// disables the durable capture.
type tmuxStartOps struct {
	tm         *Tmux
	runtimeDir string
	// setupMaxTimeout enables the activity-aware setup budget
	// ([session] setup_max_timeout, Config.SetupMaxTimeout): when > 0,
	// runSetupCommand replaces its fixed wall-clock deadline with
	// "no output for `timeout`" (idle) plus this absolute ceiling.
	setupMaxTimeout time.Duration
	// secrets are the session's credential values, redacted out of every
	// pane capture and crash artifact this startup produces. Built by
	// newTmuxStartOps; a zero value simply redacts nothing.
	secrets []string
	// freshStart marks a session this startup created from nothing, so a
	// partially-delivered startup prompt can be discarded outright. Relaunch
	// and RunLive drive an already-warm box and must leave it standing on
	// failure (see Provider.Relaunch), so they set this false.
	freshStart bool
	// monitorClock is the time source of runSetupCommand's activity-aware
	// budget. Nil means the real clock; tests inject a fake so the idle
	// window is decided by what the command printed, not by host speed.
	monitorClock execgrace.Clock
	// programStatus is the session's program-status capture declaration
	// (runtime.Config.ProgramStatus), armed on the agent pane at create and
	// respawn. The zero value arms nothing.
	programStatus runtime.ProgramStatusArm
}

// newTmuxStartOps builds the startup adapter for one session, deriving the
// redaction secret list from that session's environment.
//
// The secrets have to come from the session config rather than the provider,
// because the credentials differ per agent and the pane is where they surface.
// Production code must use this constructor rather than a struct literal — a
// literal compiles fine and produces output that still looks like a diagnostic,
// so a forgotten field is invisible. TestProductionStartOpsUseTheConstructor
// enforces that.
// startOps builds the start-ops for a production session. Every Provider
// entry point that starts, relaunches, or drives a live session goes through
// here rather than calling newTmuxStartOps directly, because the runtime dir
// is the only thing that makes the start-crash and startup-nudge-unconfirmed
// diagnostics reachable, and two of the three call sites passed "" -- so
// Relaunch and RunLive suppressed an unconfirmed startup nudge and then
// recorded it nowhere, returning success with neither confirmed delivery nor
// the durable evidence that suppression is predicated on (dr-6siig HIGH 2).
// Passing the field explicitly at each site is what let two of them omit it;
// TestProductionStartOpsCarryRuntimeDir asserts this stays the only
// production construction, so the defect cannot recur by omission.
func (p *Provider) startOps(cfg runtime.Config, freshStart bool) *tmuxStartOps {
	return newTmuxStartOps(p.tm, p.cfg.RuntimeDir, p.cfg.SetupMaxTimeout, cfg, freshStart)
}

func newTmuxStartOps(tm *Tmux, runtimeDir string, setupMaxTimeout time.Duration, cfg runtime.Config, freshStart bool) *tmuxStartOps {
	return &tmuxStartOps{
		tm:              tm,
		runtimeDir:      runtimeDir,
		setupMaxTimeout: setupMaxTimeout,
		secrets:         runtime.SetupCommandSecrets(cfg.Env),
		freshStart:      freshStart,
		programStatus:   cfg.ProgramStatus,
	}
}

const (
	defaultReadyProbeTimeout = 15 * time.Second
	minReadyProbeTimeout     = 5 * time.Second
	maxReadyProbeTimeout     = 60 * time.Second
	readyProbeSlack          = 5 * time.Second
	startupPaneCaptureLines  = 80
	setupCommandOutputLimit  = 4096
	setupCommandWaitDelay    = 2 * time.Second
	// setupCancelGrace is the rollback-trap budget when the activity-aware
	// setup budget is enabled: after the group interrupt, the setup script
	// gets this long to restore any staged state before the forced kill.
	setupCancelGrace = 10 * time.Second
)

func (o *tmuxStartOps) createSession(name, workDir, command string, env map[string]string) error {
	if command != "" || len(env) > 0 {
		return o.tm.newSessionWithCommandAndEnv(name, workDir, command, env, o.programStatus)
	}
	return o.tm.NewSession(name, workDir)
}

// respawnAgent relaunches the agent command in the session's existing agent
// pane (respawn-pane -k on the agentPaneTarget pane, never the active one),
// reusing the warm box and its session environment. The launch-half of the
// un-weld relaunch path.
//
// respawn-pane takes no env argument: the new process inherits the tmux server's
// global environment as filtered by the SESSION environment, so a withheld
// credential or trigger id has to already be marked removed there.
// NewSessionWithCommandAndEnv does that at provision time, and this re-asserts it
// because a warm box is explicitly long-lived — one provisioned by an older gc,
// whose create path only built the one-shot `env -u` prefix (or exported the
// seat's own trigger ids with -e), would otherwise hand the respawned agent that
// value for the rest of the box's life. Re-marking a key already marked is a
// no-op, and only the keys durableWithholdKeys names are marked, so a relaunch
// that withholds none of them costs no extra tmux call at all.
func (o *tmuxStartOps) respawnAgent(name, workDir, command string, env map[string]string) error {
	if err := o.tm.markSessionEnvRemoved(name, durableWithholdKeys(env)); err != nil {
		return err
	}
	// A warm box created before the agent-pane marker (or whose mark failed)
	// is marked here while it still has only the agent's pane.
	o.tm.adoptAgentPane(name)
	if err := o.tm.respawnPaneWithWorkDir(name, workDir, command, o.programStatus); err != nil {
		return err
	}
	// The respawned process inherits the session environment's identity;
	// the pane's fence names it (best-effort, see republishInputFence).
	o.tm.republishInputFence(name)
	return nil
}

func (o *tmuxStartOps) isSessionRunning(name string) bool {
	return o.tm.IsSessionRunning(name)
}

// isRuntimeRunning reports a process table it cannot read as an error
// wrapping runtime.ErrRuntimeUnavailable, never as a dead agent.
func (o *tmuxStartOps) isRuntimeRunning(name string, processNames []string) (bool, error) {
	return o.tm.runtimeRunning(name, processNames)
}

func (o *tmuxStartOps) killSession(name string) error {
	return o.tm.KillSessionWithProcesses(name)
}

func (o *tmuxStartOps) waitForCommand(ctx context.Context, name string, timeout time.Duration) error {
	return o.tm.WaitForCommand(ctx, name, supportedShells, timeout)
}

func (o *tmuxStartOps) acceptStartupDialogs(ctx context.Context, name string) error {
	return o.tm.AcceptStartupDialogs(ctx, name)
}

// waitForReady polls the agent pane, not the active one: a human's split or
// window showing a prompt must not pass for the agent being ready.
func (o *tmuxStartOps) waitForReady(ctx context.Context, name string, rc *RuntimeConfig, timeout time.Duration) error {
	target, err := o.tm.agentPaneTarget(name)
	if err != nil {
		return err
	}
	if !o.tm.shadowing() || rc == nil || rc.Tmux == nil || (rc.Tmux.ReadyPromptPrefix == "" && rc.Tmux.ReadyDelayMs <= 0) {
		return o.tm.WaitForRuntimeReady(ctx, target, rc, timeout)
	}
	err = o.tm.WaitForRuntimeReady(ctx, target, rc, timeout)
	o.tm.shadowReadiness(name, time.Now(), err)
	return err
}

// startupLadderShadower is the start ops' shadow seam for the startup
// ladder's decisions, at each send and each busy look (startup_ladder); ops
// that do not implement it record nothing.
type startupLadderShadower interface {
	shadowStartupLadder(name string, send func() error, busy func() (bool, error)) (func() error, func() (bool, error))
}

// shadowStartupLadder wraps send and busy to record each ladder decision
// beside the program's record (Tmux.shadowStartupLadder). Off shadow, both
// are returned as they are.
func (o *tmuxStartOps) shadowStartupLadder(name string, send func() error, busy func() (bool, error)) (func() error, func() (bool, error)) {
	return o.tm.shadowStartupLadder(name, send, busy)
}

// startupLadderDecider is the start ops' seam for the startup ladder's
// decisions under the program-status switch on (Tmux.programStartupLadder),
// and for the nudge a ladder the program's record held back through hands
// back to the start's caller; ops that do not implement it decide with the
// scan alone.
type startupLadderDecider interface {
	programStartupLadder(name string, arm runtime.ProgramStatusArm, send func() error, busy func() (bool, error)) (func() error, func() (bool, error))
	handBackStartupNudge(name, nudge string)
}

// programStartupLadder wraps send and busy to decide with the program's
// record under the switch on, for a start whose arm opts into it
// (Tmux.programStartupLadder). Otherwise both are returned as they are.
func (o *tmuxStartOps) programStartupLadder(name string, arm runtime.ProgramStatusArm, send func() error, busy func() (bool, error)) (func() error, func() (bool, error)) {
	return o.tm.programStartupLadder(name, arm, send, busy)
}

// handBackStartupNudge keeps nudge for the start's caller to take
// (Provider.TakeStartupNudgeHandback).
func (o *tmuxStartOps) handBackStartupNudge(name, nudge string) {
	o.tm.handbacks.set(name, nudge)
}

func (o *tmuxStartOps) hasSession(name string) (bool, error) {
	return o.tm.HasSession(name)
}

// capturePane returns the dead pane's output with credentials removed.
//
// This is the redaction chokepoint for the whole startup-failure path: the one
// caller folds the result into a returned error AND writes it to disk, so
// redacting here covers both without either site having to remember. The
// capture is joined (-J) because tmux otherwise breaks the text at the pane
// width, and a credential split across two lines by a newline tmux inserted is
// a credential substring matching cannot find.
func (o *tmuxStartOps) capturePane(name string, lines int) (string, error) {
	// The agent pane's output, never a human split's (agentPaneTarget).
	target, err := o.tm.agentPaneTarget(name)
	if err != nil {
		return "", err
	}
	content, err := o.tm.CapturePaneJoined(target, lines)
	return runtime.RedactSecrets(content, o.secrets), err
}

// paneDeadInfo returns the dead pane's exit status and terminating signal.
func (o *tmuxStartOps) paneDeadInfo(name string) (status, signal string) {
	return o.tm.PaneDeadInfo(name)
}

// recordStartCrash persists a per-session start-crash diagnostic so an
// immediate start-crash leaves a durable on-disk artifact (the transient
// start error is otherwise lost). It records the dead pane's exit status and
// terminating signal (read once by the caller, which also classifies them)
// alongside the captured pane output. Best-effort: a
// disabled capture (empty runtimeDir) or any I/O error returns "" without
// affecting startup. Returns the artifact path when written.
//
// The artifact is redacted again here and written owner-only. Redacting twice
// is deliberate: capturePane already cleans the text this caller passes, but
// this is the copy that outlives the session, and a future caller reaching for
// a durable crash record should not have to know which of its arguments were
// pre-sanitized.
func (o *tmuxStartOps) recordStartCrash(name, paneContent, status, signal string) string {
	if o.runtimeDir == "" {
		return ""
	}
	paneContent = runtime.RedactSecrets(paneContent, o.secrets)

	var b strings.Builder
	fmt.Fprintf(&b, "session: %s\n", name)
	if status != "" {
		fmt.Fprintf(&b, "exit-status: %s\n", status)
	}
	if signal != "" {
		fmt.Fprintf(&b, "signal: %s\n", signal)
	}
	writeDiagnosticTextBlock(&b, "--- last pane output ---\n", paneContent)

	return o.writeDiagnostic(name, "start-stderr.log", b.String())
}

// recordUnconfirmedNudge persists a durable diagnostic artifact when the
// startup nudge is delivered but not confirmed ([ErrNudgeSubmitUnconfirmed]).
// The startup nudge has no retry-capable caller (see launchOrchestration), so
// unlike the queue-path nudge — which requeues on this error and gets a
// bounded number of fresh attempts — a lost startup nudge would otherwise be
// invisible with no other record. This mirrors recordStartCrash's diagnostic
// capture (same runtimeDir/sessions/<name>/ location, same best-effort
// semantics): a disabled capture (empty runtimeDir) or any I/O error returns
// "" without affecting startup. Returns the artifact path when written.
func (o *tmuxStartOps) recordUnconfirmedNudge(name, message string, cause error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "session: %s\n", name)
	fmt.Fprintf(&b, "cause: %v\n", cause)
	writeDiagnosticTextBlock(&b, "--- startup nudge text ---\n", message)

	return o.writeDiagnostic(name, "startup-nudge-unconfirmed.log", b.String())
}

// writeDiagnostic writes a per-session diagnostic and warns on stderr when the
// write was attempted and failed. Every caller here has already suppressed the
// underlying error on the promise that this artifact exists; discarding the
// write error too would leave the operation returning success with neither
// confirmation nor evidence, which is exactly the silent loss the artifacts
// were added to close.
func (o *tmuxStartOps) writeDiagnostic(name, filename, content string) string {
	path, err := writeSessionDiagnosticFile(o.runtimeDir, name, filename, content)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: session %q diagnostic %s not written: %v\n", name, filename, err)
	}
	return path
}

func discardPartialStartup(err error, killWithProcesses, killSession func() error) error {
	if !errors.Is(err, errPartialPasteDelivery) {
		return err
	}
	killErr := killWithProcesses()
	if killErr == nil || errors.Is(killErr, ErrSessionNotFound) || errors.Is(killErr, ErrNoServer) {
		return err
	}
	fallbackErr := killSession()
	if fallbackErr == nil || errors.Is(fallbackErr, ErrSessionNotFound) || errors.Is(fallbackErr, ErrNoServer) {
		return errors.Join(err, fmt.Errorf("discard partial startup session with process cleanup: %w", killErr))
	}
	return errors.Join(err, fmt.Errorf("discard partial startup session: process cleanup: %w; fallback kill: %w", killErr, fallbackErr))
}

// writeDiagnosticTextBlock appends a labeled text block to a diagnostic
// builder, normalizing a missing trailing newline. Shared by
// recordStartCrash, recordUnconfirmedNudge, and Tmux.recordUnconfirmedSubmit.
func writeDiagnosticTextBlock(b *strings.Builder, label, text string) {
	b.WriteString(label)
	b.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		b.WriteByte('\n')
	}
}

// writeSessionDiagnosticFile writes a per-session diagnostic artifact under
// the city's session-diagnostics directory, as <dir>/<name>/<filename>. The
// directory comes from citylayout so the writers and gc doctor's
// nudge-unconfirmed check resolve one path rather than two literals; they did
// not, and every artifact this function wrote was invisible to that check.
//
// It returns ("", nil) when capture is disabled (empty runtimeDir) and
// ("", err) when the write was attempted and failed. The distinction is the
// point: callers promise a durable record when they suppress a delivery
// error, so a failed write has to be reportable rather than indistinguishable
// from a deliberately disabled one. Callers still do not fail the operation on
// it -- they warn -- because treating an unconfirmable delivery as a failure
// would duplicate every nudge on provider families that can never confirm.
//
// Owner-only, via the private writers rather than os.MkdirAll/os.WriteFile:
// every artifact routed through here is captured pane output or nudge text,
// which is exactly the material the redaction pass upstream cannot be trusted
// to have caught in full. startcrash_redaction_test asserts the 0600.
func writeSessionDiagnosticFile(runtimeDir, name, filename, content string) (string, error) {
	sessionsDir := citylayout.SessionDiagnosticsDirForRuntimeDir(runtimeDir)
	if sessionsDir == "" {
		return "", nil
	}
	dir := filepath.Join(sessionsDir, name)
	if err := runtime.EnsurePrivateDir(dir); err != nil {
		return "", fmt.Errorf("creating session diagnostic dir %s: %w", dir, err)
	}
	path := filepath.Join(dir, filename)
	if err := runtime.WritePrivateFile(path, []byte(content)); err != nil {
		return "", fmt.Errorf("writing session diagnostic %s: %w", path, err)
	}
	return path, nil
}

func (o *tmuxStartOps) sendKeys(name, text string) error {
	err := o.tm.nudgeStartupSession(name, text)
	if !o.freshStart {
		// Relaunch and RunLive drive a box this startup did not create, and
		// Provider.Relaunch documents that a failure leaves it in place. Report
		// the partial delivery instead of tearing down a warm session.
		return err
	}
	// Belt-and-braces on the fresh-start path only: Provider.Start already
	// calls the token-guarded cleanupFailedStart for any error returned here,
	// so this kill is redundant cleanup rather than the only cleanup.
	return discardPartialStartup(
		err,
		func() error { return o.tm.KillSessionWithProcesses(name) },
		func() error { return o.tm.KillSession(name) },
	)
}

// paneBusy reports whether the target agent pane is showing a busy/
// processing indicator right now — used between startup-nudge retries to
// avoid blindly re-running the full C-u/paste/submit cycle against a pane
// that already went busy (see sendStartupNudgeWithRetry).
func (o *tmuxStartOps) paneBusy(name string) (bool, error) {
	target, err := o.tm.agentInputTarget(name)
	if err != nil {
		return false, err
	}
	return o.tm.paneBusy(target)
}

func (o *tmuxStartOps) setRemainOnExit(name string) error {
	return o.tm.SetRemainOnExit(name, true)
}

func (o *tmuxStartOps) disableMouseAndActivity(name string) error {
	o.tm.run("set-option", "-t", name, "mouse", "off")             //nolint:errcheck
	o.tm.run("set-option", "-wt", name, "monitor-activity", "off") //nolint:errcheck
	return nil
}

// applyMouseMode leaves the session's mouse option and the agent window's
// monitor-activity option as doStartSession leaves a session it creates: both
// "off" when mouseOn is false (disableMouseAndActivity), and neither set when
// mouseOn is true, so the global settings show through. The agent pane is the
// target, so a window a human opened and focused is left alone.
func (o *tmuxStartOps) applyMouseMode(name string, mouseOn bool) error {
	target, err := o.tm.agentPaneTarget(name)
	if err != nil {
		return err
	}
	if mouseOn {
		_, mouseErr := o.tm.run("set-option", "-u", "-t", target, "mouse")
		_, activityErr := o.tm.run("set-option", "-wu", "-t", target, "monitor-activity")
		return errors.Join(mouseErr, activityErr)
	}
	_, mouseErr := o.tm.run("set-option", "-t", target, "mouse", "off")
	_, activityErr := o.tm.run("set-option", "-w", "-t", target, "monitor-activity", "off")
	return errors.Join(mouseErr, activityErr)
}

func (o *tmuxStartOps) runSetupCommand(ctx context.Context, cmd string, env map[string]string, timeout time.Duration) error {
	// Read the base env before arming the deadline, so the read is not the
	// command's. During a native store open it is the environment as the open
	// found it.
	baseEnv := execenv.Environ()
	// Deadline shape: with setupMaxTimeout unset (the default) the command
	// gets the historical fixed wall-clock deadline. With it set, the budget
	// is activity-aware instead — timeout bounds output SILENCE and
	// setupMaxTimeout bounds total runtime — so a slow-but-streaming setup
	// command (e.g. a large worktree checkout) is no longer killed while
	// visibly making progress, and a hung one still dies.
	idle, grace := time.Duration(0), setupCommandWaitDelay
	if o.setupMaxTimeout > 0 {
		idle, grace = timeout, setupCancelGrace
	}
	mon := execgrace.NewMonitorWithClock(ctx, idle, o.setupMaxTimeout, o.monitorClock)
	defer mon.Stop()
	runCtx := mon.Context()
	if !mon.Enabled() {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	c := exec.CommandContext(runCtx, "sh", "-c", cmd)
	if workDir := strings.TrimSpace(env["GC_DIR"]); workDir != "" {
		c.Dir = workDir
	}
	c.Env = baseEnv
	for k, v := range env {
		c.Env = append(c.Env, k+"="+v)
	}
	// Expose the tmux socket name so session_setup scripts can use
	// "tmux -L $GC_TMUX_SOCKET" to reach the correct server.
	if o.tm.cfg.SocketName != "" {
		c.Env = append(c.Env, "GC_TMUX_SOCKET="+o.tm.cfg.SocketName)
	}
	stdout := newCommandOutputTail(setupCommandOutputLimit)
	stderr := newCommandOutputTail(setupCommandOutputLimit)
	c.Stdout = mon.Writer(stdout)
	c.Stderr = mon.Writer(stderr)
	// Cooperative cancellation (execgrace.Apply): deadline expiry sends SIGTERM to
	// the command's process group first so shell rollback traps — e.g.
	// worktree-setup.sh restoring content it staged aside — run before the
	// forced kill. Go's default context-cancel is SIGKILL, which is
	// untrappable and stranded such staged state. The grace doubles as the
	// WaitDelay that force-closes the capture pipes after the command exits
	// or is canceled, even if background descendants still hold them open.
	execgrace.Apply(c, grace)
	if err := c.Run(); err != nil {
		// ErrWaitDelay means the command itself exited successfully and
		// only the force-closed pipes ended the wait: a setup command that
		// daemonizes a child holding inherited stdio and exits 0 succeeded.
		if errors.Is(err, exec.ErrWaitDelay) {
			return nil
		}
		// context.Cause surfaces which budget fired (execgrace.ErrIdle,
		// execgrace.ErrCeiling, or the fixed deadline's DeadlineExceeded).
		if ctxErr := context.Cause(runCtx); ctxErr != nil && runCtx.Err() != nil {
			err = fmt.Errorf("%w: %w", ctxErr, err)
		}
		return setupCommandFailure(err, stdout, stderr, runtime.SetupCommandSecrets(env))
	}
	return nil
}

// commandOutputTail reports only the last limit bytes written, but retains
// [runtime.OutputTailRetention] bytes, so redaction sees a whole value before
// the reported window is cut out of it.
type commandOutputTail struct {
	limit   int
	retain  int
	written int
	buf     []byte
}

func newCommandOutputTail(limit int) *commandOutputTail {
	return &commandOutputTail{limit: limit, retain: runtime.OutputTailRetention(limit)}
}

func (b *commandOutputTail) Write(p []byte) (int, error) {
	b.written += len(p)
	if b.retain <= 0 {
		return len(p), nil
	}
	if len(p) >= b.retain {
		b.buf = append(b.buf[:0], p[len(p)-b.retain:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.retain {
		copy(b.buf, b.buf[len(b.buf)-b.retain:])
		b.buf = b.buf[:b.retain]
	}
	return len(p), nil
}

// Detail renders the tail with secrets scrubbed. Redaction is this type's job
// rather than the caller's because only it knows the retained buffer is wider
// than the window it reports, and [runtime.RedactSecretsTail] has to see the
// wider one.
func (b *commandOutputTail) Detail(label string, secrets []string) string {
	text, trimmed := runtime.RedactSecretsTail(string(b.buf), b.limit, secrets)
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if trimmed || b.written > len(b.buf) {
		text = "... " + text
	}
	return label + ": " + text
}

// setupCommandFailure folds a bounded tail of both streams into the failure.
// The tails are scrubbed against [runtime.SetupCommandSecrets] because this
// error is durable — it reaches logs, the event bus and bead notes — and a
// setup command echoing a credential it was handed (a `set -x` trace, a failing
// curl printing its header) would otherwise park that credential there
// permanently.
func setupCommandFailure(err error, stdout, stderr *commandOutputTail, secrets []string) error {
	stderrDetail := stderr.Detail("stderr", secrets)
	stdoutDetail := stdout.Detail("stdout", secrets)
	switch {
	case stderrDetail != "" && stdoutDetail != "":
		return fmt.Errorf("%w; %s; %s", err, stderrDetail, stdoutDetail)
	case stderrDetail != "":
		return fmt.Errorf("%w; %s", err, stderrDetail)
	case stdoutDetail != "":
		return fmt.Errorf("%w; %s", err, stdoutDetail)
	default:
		return err
	}
}

func startupReadyProbeTimeout(cfg runtime.Config) time.Duration {
	if cfg.ReadyDelayMs <= 0 {
		if cfg.ReadyPromptPrefix != "" {
			return defaultReadyProbeTimeout
		}
		return 0
	}
	timeout := time.Duration(cfg.ReadyDelayMs)*time.Millisecond + readyProbeSlack
	if timeout < minReadyProbeTimeout {
		timeout = minReadyProbeTimeout
	}
	if timeout > maxReadyProbeTimeout {
		timeout = maxReadyProbeTimeout
	}
	return timeout
}

// ignoreDeadlineIfSessionAlive treats a deadline that passed during stage as
// success when the session is alive and running. Otherwise it returns err
// labeled with stage, or the dead-session error.
func ignoreDeadlineIfSessionAlive(ops startOps, name, stage string, err error) error {
	if !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", stage, err)
	}
	alive, hasErr := ops.hasSession(name)
	if hasErr != nil {
		return fmt.Errorf("verifying session after ready deadline: %w", hasErr)
	}
	if alive && ops.isSessionRunning(name) {
		return nil
	}
	if alive {
		return startupDeadSessionError(ops, name)
	}
	return fmt.Errorf("%s: %w", stage, err)
}

func startupDeadSessionError(ops startOps, name string) error {
	pane, err := ops.capturePane(name, startupPaneCaptureLines)
	if err != nil {
		pane = ""
	} else {
		pane = strings.TrimSpace(pane)
	}
	// Read the corpse's exit facts once: the durable record and the capacity
	// classification below must describe the same observation.
	status, signal := ops.paneDeadInfo(name)
	// Persist a durable crash diagnostic (exit status + signal + pane output)
	// so the immediate-exit reason survives the transient start error. Recorded
	// even when the pane is empty, so an exit-before-render crash still leaves
	// the exit status/signal on disk. Best-effort: "" when capture is disabled.
	diagPath := ops.recordStartCrash(name, pane, status, signal)
	var died error
	switch {
	case pane != "" && diagPath != "":
		died = fmt.Errorf("%w: session %q; diagnostic written to %s; last pane output:\n%s",
			runtime.ErrSessionDiedDuringStartup, name, diagPath, pane)
	case pane != "":
		died = fmt.Errorf("%w: session %q; last pane output:\n%s",
			runtime.ErrSessionDiedDuringStartup, name, pane)
	case diagPath != "":
		died = fmt.Errorf("%w: session %q; diagnostic written to %s",
			runtime.ErrSessionDiedDuringStartup, name, diagPath)
	default:
		died = startupSessionDiedError(name)
	}
	// A clean EX_TEMPFAIL exit is the launcher declaring the endpoint refused
	// the start. Only the exit status classifies; the pane text never does.
	if signal == "" && status == strconv.Itoa(runtime.ExitCodeTempFail) {
		return &runtime.CapacityError{ExitCode: runtime.ExitCodeTempFail, Source: runtime.CapacitySourceExitStatus, Err: died}
	}
	return died
}

func startupSessionDiedError(name string) error {
	return fmt.Errorf("%w: session %q", runtime.ErrSessionDiedDuringStartup, name)
}

func failIfSessionDiedDuringStartupProbe(ops startOps, name string) error {
	alive, err := ops.hasSession(name)
	if err != nil {
		return fmt.Errorf("verifying session after startup probe: %w", err)
	}
	if alive && ops.isSessionRunning(name) {
		return nil
	}
	if alive {
		return startupDeadSessionError(ops, name)
	}
	return nil
}

// doStartSession is the pure startup orchestration logic.
// Testable via fakeStartOps without a real tmux server.
// The setupTimeout parameter controls the per-command timeout for
// session_setup, session_setup_script, and pre_start commands.
func doStartSession(ctx context.Context, ops startOps, name string, cfg runtime.Config, setupTimeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("tmux start for %q: %w", name, err)
	}

	// Step 0: Run pre-start commands (directory/worktree preparation).
	if err := runPreStart(ctx, ops, name, cfg, setupTimeout); err != nil {
		return fmt.Errorf("running pre_start: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("running pre_start: %w", err)
	}

	// Step 1: Ensure fresh session (zombie detection).
	if err := ensureFreshSession(ops, name, cfg); err != nil {
		return err
	}

	// Enable remain-on-exit for crash forensics. Best-effort.
	_ = ops.setRemainOnExit(name)
	// Headless sessions disable mouse tracking and monitor-activity to avoid
	// terminal escape sequences leaking into agent stdin during controller polls.
	if !cfg.MouseOn {
		_ = ops.disableMouseAndActivity(name)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("creating session: %w", err)
	}

	// Apply the lifecycle gating and (for a managed, non-one-shot session) run
	// the post-creation orchestration. Shared with the relaunch path.
	return finishLaunch(ctx, ops, name, cfg, setupTimeout)
}

// finishLaunch applies the lifecycle gating (one-shot / no-managed-hints) and,
// for a managed non-one-shot session, runs the post-launch orchestration. It is
// the shared tail of doStartSession (after box creation) and doRelaunchSession
// (after respawning the agent in a warm box): both reach a session whose agent
// pane has just been launched and need identical readiness/setup handling.
func finishLaunch(ctx context.Context, ops startOps, name string, cfg runtime.Config, setupTimeout time.Duration) error {
	if cfg.Lifecycle == runtime.LifecycleOneShot {
		return nil
	}

	if !runtime.HasManagedStartupHints(cfg) {
		// Fire-and-forget: caller may SendImmediate before the agent is
		// fully interactive. This is an accepted narrow race — it only
		// occurs when no readiness hints are configured, and the message
		// lands in tmux scrollback where the agent picks it up at its
		// next turn boundary.
		return nil
	}

	// Steps 2-6.5: the post-creation launch orchestration. Extracted so the
	// un-weld's relaunch path (respawn the agent in a warm session, then re-run
	// this) can reuse it without re-creating the session.
	return launchOrchestration(ctx, ops, name, cfg, setupTimeout)
}

// doRelaunchSession relaunches the agent inside an ALREADY-PROVISIONED (warm) box
// without re-creating it: it respawns the agent pane with the (possibly changed)
// launch command, applies the (possibly changed) MouseOn options, then re-runs
// the post-launch orchestration. This is the in-repo
// pragmatic half of the runtime/transport un-weld (B1) — Provision still owns box
// creation; this owns the agent's launch into a box that already exists. The box
// MUST exist: a missing session is an error, not a silent re-provision (the
// reconciler decides whether to Provision first). On a respawn failure the warm
// box is left in place so the caller can retry or reprovision.
func doRelaunchSession(ctx context.Context, ops startOps, name string, cfg runtime.Config, setupTimeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("relaunch for %q: %w", name, err)
	}

	alive, err := ops.hasSession(name)
	if err != nil {
		return fmt.Errorf("relaunch: verifying session %q: %w", name, err)
	}
	if !alive {
		return fmt.Errorf("relaunch: %w: %s (box must be provisioned first)", runtime.ErrSessionNotFound, name)
	}

	// Run pre_start before respawning: relaunch re-homes the agent into a
	// possibly different (or not-yet-prepared) WorkDir, and launching into an
	// unprepared workDir can point agents at the wrong repo — the same
	// rationale that makes pre_start failures fatal in doStartSession.
	if err := runPreStart(ctx, ops, name, cfg, setupTimeout); err != nil {
		return fmt.Errorf("relaunch: running pre_start: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("relaunch: running pre_start: %w", err)
	}

	fullCommand, promptFile, err := buildLaunchCommand(name, cfg)
	if err != nil {
		return err
	}
	if err := ops.respawnAgent(name, cfg.WorkDir, fullCommand, cfg.Env); err != nil {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("relaunch: respawning agent in session %q: %w", name, err))
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("relaunch: respawning agent in session %q: %w", name, err)
	}
	// MouseOn is launch-half, so a mouse_mode change relaunches the agent in
	// this box, whose options doStartSession set for the old value. Apply the
	// new one the same way. Best-effort, as in doStartSession.
	_ = ops.applyMouseMode(name, cfg.MouseOn)

	return finishLaunch(ctx, ops, name, cfg, setupTimeout)
}

// startupDialogWarningOut receives startup-dialog warnings (a var so tests can
// capture it).
var startupDialogWarningOut io.Writer = os.Stderr

// launchOrchestration runs the post-agent-launch startup steps against a session
// whose agent pane has just been created (doStartSession) or respawned (the
// un-weld relaunch path): wait for the agent command, accept startup dialogs
// (before and after readiness), wait for readiness, verify the session survived,
// run session_setup, send the startup nudge, and apply session_live. The caller
// is responsible for the lifecycle gating (one-shot / no-managed-hints) before
// invoking this — these steps assume a managed, non-one-shot session.
func launchOrchestration(ctx context.Context, ops startOps, name string, cfg runtime.Config, setupTimeout time.Duration) error {
	// Step 2: Wait for agent command to appear (not still in shell).
	if len(cfg.ProcessNames) > 0 {
		_ = ops.waitForCommand(ctx, name, 30*time.Second) // best-effort, non-fatal
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for agent command: %w", err)
		}
	}

	// Step 3: Accept startup dialogs (workspace trust + bypass permissions).
	// Always attempted when process names are set, since any Claude-like
	// agent may show a trust dialog regardless of EmitsPermissionWarning.
	if runtime.ShouldAcceptStartupDialogs(cfg) {
		// Best-effort: a trust dialog left unconfirmed here is retried by
		// the post-readiness pass below, which reports it if it persists.
		_ = ops.acceptStartupDialogs(ctx, name)
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("accepting startup dialogs: %w", err)
		}
	}

	// Step 4: Wait for runtime readiness.
	if cfg.ReadyPromptPrefix != "" || cfg.ReadyDelayMs > 0 {
		rc := &RuntimeConfig{Tmux: &RuntimeTmuxConfig{
			ReadyPromptPrefix: cfg.ReadyPromptPrefix,
			ReadyDelayMs:      cfg.ReadyDelayMs,
			ProcessNames:      cfg.ProcessNames,
		}}
		if err := ops.waitForReady(ctx, name, rc, startupReadyProbeTimeout(cfg)); err != nil {
			if deadErr := failIfSessionDiedDuringStartupProbe(ops, name); deadErr != nil {
				return deadErr
			}
		}
		if err := ctx.Err(); err != nil {
			return ignoreDeadlineIfSessionAlive(ops, name, "waiting for readiness", err)
		}
	}

	// Some CLIs surface trust or permissions dialogs only after their initial
	// ready screen. Re-run dialog acceptance after readiness so late dialogs do
	// not strand the session in an unusable startup state.
	if runtime.ShouldAcceptStartupDialogs(cfg) {
		// Best-effort, but a trust dialog this last pass still could not
		// confirm is left on screen with the cursor off the trust row, where
		// any later Enter would answer it. Say so instead of dropping it.
		if err := ops.acceptStartupDialogs(ctx, name); errors.Is(err, runtime.ErrWorkspaceTrustUnconfirmed) {
			_, _ = fmt.Fprintf(startupDialogWarningOut, "warning: session %q: %v\n", name, err)
		}
		if err := ctx.Err(); err != nil {
			return ignoreDeadlineIfSessionAlive(ops, name, "accepting startup dialogs after readiness", err)
		}
	}

	// Step 5: Verify session survived startup.
	alive, err := ops.hasSession(name)
	if err != nil {
		return fmt.Errorf("verifying session: %w", err)
	}
	if !alive {
		return startupSessionDiedError(name)
	}
	if !ops.isSessionRunning(name) {
		return startupDeadSessionError(ops, name)
	}

	// Step 5.5: Run session setup commands and script.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("verifying session: %w", err)
	}
	runSessionSetup(ctx, ops, name, cfg, os.Stderr, setupTimeout)

	// Step 6: Send nudge text if configured.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("running session_setup: %w", err)
	}
	_, nudgeInInitialPrompt := codexInitialPrompt(cfg)
	if cfg.Nudge != "" && !nudgeInInitialPrompt {
		send := func() error { return ops.sendKeys(name, cfg.Nudge) }
		busy := func() (bool, error) { return ops.paneBusy(name) }
		if sh, ok := ops.(startupLadderShadower); ok {
			send, busy = sh.shadowStartupLadder(name, send, busy)
		}
		decider, decides := ops.(startupLadderDecider)
		if decides {
			send, busy = decider.programStartupLadder(name, cfg.ProgramStatus, send, busy)
		}
		if err := sendStartupNudgeWithRetry(ctx,
			send,
			func(d time.Duration) { _ = sleepWithContext(ctx, d) },
			busy); err != nil {
			// A resume-mode (or cold-start) session's startup nudge races the
			// TUI's own boot: readiness detection and the TUI actually being
			// able to accept input are not the same moment, so a submit
			// injected right after waitForReady returns can land unconfirmed
			// even though the session itself is alive and verified above
			// (see sendStartupNudgeWithRetry). The startup nudge has no
			// retry-capable caller beyond the bounded ladder just spent, so
			// exhausting it is a warning, not a start failure: the session
			// starts, but the agent may sit silently idle with the nudge
			// still drafted in its input line rather than acted on. A submit
			// proven delivered but never observed busy
			// (ErrNudgeSubmitDeliveredUnobserved) is the same warning-not-
			// failure case for a different reason: the ladder above already
			// refuses to retry it (retrying would re-inject a message the
			// session already received), so by the time it reaches here
			// delivery is proven and only the observation missed it. A nudge
			// whose interrupting submit a running turn held back through the
			// whole ladder (runtime.ErrSessionBusy, its typed message
			// cleared; errNudgeSubmitHeld, still typed) was not delivered: a
			// startup turn started from an argv prompt can outlast the
			// ladder. That is a warning too, with no claim of delivery. Any
			// other error still fails the start.
			// A nudge the program's own record held back through the whole
			// ladder (errStartupNudgeBlocked, switch on only: a dialog the
			// nudge would answer) was not typed. It is a warning too, never a
			// start failure (design §10.2 row A20), and the nudge is handed
			// back for the start's caller to queue behind the dialog.
			switch {
			case errors.Is(err, errStartupNudgeBlocked):
				fmt.Fprintf(os.Stderr, "warning: startup nudge to %q not delivered: %v\n", name, err)
				if decides {
					decider.handBackStartupNudge(name, cfg.Nudge)
				}
			case errors.Is(err, runtime.ErrSessionBusy), errors.Is(err, errNudgeSubmitHeld):
				fmt.Fprintf(os.Stderr, "warning: startup nudge to %q not delivered: a running turn held its submit back: %v\n", name, err)
			case errors.Is(err, ErrNudgeSubmitUnconfirmed), errors.Is(err, ErrNudgeSubmitDeliveredUnobserved):
				fmt.Fprintf(os.Stderr, "warning: startup nudge to %q delivered but not confirmed after retries: %v\n", name, err)
			default:
				return fmt.Errorf("sending startup nudge: %w", err)
			}
			// The stderr warning alone is not a durable record (Layer 0
			// session output is not retained), so an unconfirmed or
			// undelivered startup nudge would otherwise vanish with nothing
			// to reconcile against afterward. Persist a diagnostic artifact
			// alongside the warning so a later observer (gc trace, a human,
			// or an automated sweep) can find and act on it.
			ops.recordUnconfirmedNudge(name, cfg.Nudge, err)
		}
	}

	// Step 6.5: Run session_live commands (idempotent, re-applicable).
	//
	// The nudge above is warning-only, but each confirm poll is a tmux
	// capture that does not watch ctx. Under load those polls consume the
	// parent deadline after the nudge was already classified unconfirmed.
	// Returning that deadline fails Start, and Provider.Start then tears
	// down a session that is still alive. Treat it like a ready-probe
	// deadline: keep going when the session survived. A real cancel, or a
	// deadline whose session has already died, still fails the start.
	// The kept session still gets its session_live commands: they run
	// detached from the lapsed deadline, each bounded by setupTimeout.
	liveCtx := ctx
	if err := ctx.Err(); err != nil {
		if err := ignoreDeadlineIfSessionAlive(ops, name, "sending startup nudge", err); err != nil {
			return err
		}
		liveCtx = context.WithoutCancel(ctx)
	}
	runSessionLive(liveCtx, ops, name, cfg, os.Stderr, setupTimeout)

	return nil
}

// startupNudgeRetryBackoffs are the delays between resend attempts when the
// startup nudge comes back ErrNudgeSubmitUnconfirmed (or deferred with
// runtime.ErrSessionBusy, see sendStartupNudgeWithRetry). Proven empirically:
// a submit injected right after readiness is observed (~0.3s into a booting
// claude TUI) sits unconfirmed, while the same injection ~6s later lands —
// readiness detection and the TUI actually accepting input are not the same
// moment. A var (not a const) so tests can shrink it.
var startupNudgeRetryBackoffs = []time.Duration{2 * time.Second, 4 * time.Second, 6 * time.Second, 8 * time.Second}

// startupNudgeRetryBudgetFraction caps the total wall-clock time
// sendStartupNudgeWithRetry may spend on retries (both the backoff sleeps AND
// the resend attempts themselves — a single send can itself take seconds:
// NudgeSession's submitEnterAndConfirm polls for the busy indicator for a
// couple of seconds per attempt before giving up) to this fraction of ctx's
// *remaining* deadline, measured once on entry. The full backoff ladder sums
// to 20s worst case even before counting per-attempt cost, but the nudge is
// a warning-only step (see the call site in launchOrchestration): exhausting
// it must still leave the majority of whatever startup budget is left for
// the steps that follow (session_live, etc.), or a robustness feature turns
// into an outright start failure whenever the busy indicator never appears.
// Half is a deliberately conservative split: it guarantees a canceled/
// exhausted ladder never consumes more of the remaining budget than it
// leaves behind.
const startupNudgeRetryBudgetFraction = 0.5

// sendStartupNudgeWithRetry calls send (a full clear+paste+submit cycle, e.g.
// ops.sendKeys) and, if it reports ErrNudgeSubmitUnconfirmed, waits out a
// backoff and calls send again — re-running the whole cycle re-pastes the
// nudge text, which self-heals a draft the still-booting TUI cleared or
// redrew. An attempt deferred with runtime.ErrSessionBusy (a running turn,
// such as the startup turn of an argv prompt, held its interrupting submit
// back, and the typed message was cleared) is retried the same way, so the
// nudge lands once that turn ends. Any other error, or exhausting the
// backoffs, returns immediately so a healthy fast boot never pays this cost.
//
// busy is checked once the backoff sleep has elapsed, right before the next
// resend, and only after an attempt that sent its submit
// (ErrNudgeSubmitUnconfirmed): a deferred attempt sent none, and its pane
// reads busy because of the very turn that held it back, which proves
// nothing about the nudge. send's own busy-indicator poll
// (submitEnterAndConfirm) only runs for a couple of seconds per attempt and
// can still miss a pane that goes busy a little later — an agent whose first
// turn started from a large argv prompt can take several more seconds to
// render its busy indicator. If busy now reports true, the earlier submit (or
// a turn that started some other way) has landed, so this returns nil instead
// of blindly re-running send's C-u/paste/submit cycle: Claude Code queues
// input typed mid-turn rather than rejecting it, so a resend against an
// already-busy pane risks enqueueing a second copy of the nudge behind the
// one that just landed (gastownhall/gascity#5019 review discussion). busy may
// be nil, in which case this check is skipped and the ladder behaves as
// before. A busy check's own error is treated the same as "not busy" —
// best-effort, never a reason to fail the retry loop itself.
//
// ctx is checked before each backoff sleep: if the start is already being
// canceled elsewhere (e.g. the supervising startup_timeout deadline), this
// stops immediately rather than sleeping through the remainder of the ladder
// only to hand back the same unconfirmed error a bit later — a canceled
// start must not be pushed past the budget it's trying to protect.
//
// The ladder is additionally bounded by startupNudgeRetryBudgetFraction of
// ctx's remaining deadline (if any), computed once on entry: a retry (the
// backoff sleep AND the resend that follows it) is only taken if the actual
// wall-clock time already spent in this function, plus the next backoff,
// still fits inside that budget. Wall-clock elapsed — not just the sum of
// intended sleep durations — is what's measured, because the dominant cost
// of an unconfirmed attempt is usually the busy-indicator poll inside send
// itself, not the backoff between attempts; bounding only the sleeps would
// let a handful of slow, always-unconfirmed sends alone blow through the
// deadline. This keeps a fully-exhausted ladder from silently eating the
// whole startup deadline before the warning-and-continue path (the caller's
// fallback for ErrNudgeSubmitUnconfirmed) gets a chance to return — the
// retry exists to make startup more robust, not to spend the deadline the
// rest of startup needs.
//
// startupNudgeNow is the clock behind that wall-clock measurement. It is a
// package variable (same shape as internal/extmsg's timeNow) so the budget
// test can advance a fake clock from its send/sleep fakes instead of really
// sleeping — the resourcecensus fixed_sleep ratchet forbids new untagged
// time.Sleep call sites, and a fake clock also makes the bound deterministic
// rather than scheduler-dependent.
var startupNudgeNow = time.Now

func sendStartupNudgeWithRetry(ctx context.Context, send func() error, sleep func(time.Duration), busy func() (bool, error)) error {
	start := startupNudgeNow()
	budget := time.Duration(-1)
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := deadline.Sub(start); remaining > 0 {
			budget = time.Duration(float64(remaining) * startupNudgeRetryBudgetFraction)
		} else {
			budget = 0
		}
	}

	var err error
	for attempt := 0; ; attempt++ {
		err = send()
		if err == nil || (!errors.Is(err, ErrNudgeSubmitUnconfirmed) && !errors.Is(err, runtime.ErrSessionBusy) && !errors.Is(err, errStartupNudgeBlocked)) {
			return err
		}
		if attempt >= len(startupNudgeRetryBackoffs) {
			return err
		}
		if ctx.Err() != nil {
			return err
		}
		next := startupNudgeRetryBackoffs[attempt]
		if budget >= 0 && startupNudgeNow().Sub(start)+next > budget {
			return err
		}
		sleep(next)
		if ctx.Err() != nil {
			return err
		}
		if busy != nil && errors.Is(err, ErrNudgeSubmitUnconfirmed) {
			if isBusy, _ := busy(); isBusy {
				return nil
			}
		}
	}
}

// runSessionSetup runs session_setup commands then session_setup_script.
// Non-fatal: warnings on failure, session still works.
func runSessionSetup(ctx context.Context, ops startOps, name string, cfg runtime.Config, stderr io.Writer, setupTimeout time.Duration) {
	if len(cfg.SessionSetup) == 0 && cfg.SessionSetupScript == "" {
		return
	}

	// Build env vars for setup commands/script.
	setupEnv := make(map[string]string, len(cfg.Env)+1)
	for k, v := range cfg.Env {
		setupEnv[k] = v
	}
	setupEnv["GC_SESSION"] = name

	// Run inline commands in order.
	for i, cmd := range cfg.SessionSetup {
		if err := ops.runSetupCommand(ctx, cmd, setupEnv, setupTimeout); err != nil {
			_, _ = fmt.Fprintf(stderr, "gc: session_setup[%d] warning: %v\n", i, err)
		}
	}

	// Run script if configured.
	if cfg.SessionSetupScript != "" {
		if err := ops.runSetupCommand(ctx, cfg.SessionSetupScript, setupEnv, setupTimeout); err != nil {
			_, _ = fmt.Fprintf(stderr, "gc: session_setup_script warning: %v\n", err)
		}
	}
}

// runSessionLive runs session_live commands (idempotent, re-applicable).
// Called at startup after nudge, and by the reconciler on live-only drift.
// Non-fatal: warnings on failure, session still works.
func runSessionLive(ctx context.Context, ops startOps, name string, cfg runtime.Config, stderr io.Writer, setupTimeout time.Duration) {
	if len(cfg.SessionLive) == 0 {
		return
	}

	// Build env vars for live commands.
	setupEnv := make(map[string]string, len(cfg.Env)+1)
	for k, v := range cfg.Env {
		setupEnv[k] = v
	}
	setupEnv["GC_SESSION"] = name

	for i, cmd := range cfg.SessionLive {
		if err := ops.runSetupCommand(ctx, cmd, setupEnv, setupTimeout); err != nil {
			_, _ = fmt.Fprintf(stderr, "gc: session_live[%d] warning: %v\n", i, err)
		}
	}
}

// runPreStart runs pre_start commands before session creation.
// Used for directory/worktree preparation. Failures are fatal because
// launching into an unprepared workDir can point agents at the wrong repo or
// skip required bootstrap state entirely.
func runPreStart(ctx context.Context, ops startOps, _ string, cfg runtime.Config, setupTimeout time.Duration) error {
	if len(cfg.PreStart) == 0 {
		return nil
	}
	setupEnv := make(map[string]string, len(cfg.Env))
	for k, v := range cfg.Env {
		setupEnv[k] = v
	}
	for i, cmd := range cfg.PreStart {
		if err := ops.runSetupCommand(ctx, cmd, setupEnv, setupTimeout); err != nil {
			return fmt.Errorf("pre_start[%d]: %w", i, err)
		}
	}
	return nil
}

// ensureFreshSession creates a session, handling stale tmux state.
// If the session already exists, returns an error (duplicate detection).
// Exceptions:
//   - dead panes (remain-on-exit corpses) are recycled even without ProcessNames
//   - if ProcessNames are configured and the agent is dead (zombie), the
//     zombie session is killed and recreated; an agent whose process table
//     cannot be read is not dead, and its session is refused like a live one
//
// With cfg.FreshOnly there are no exceptions.
//
// maxInlinePromptLen is the threshold above which prompts are written to a
// temp file and read back via $(cat ...) inside the tmux session. tmux
// new-session passes the command through a fixed-size protocol buffer
// (~2KB) so large prompts cause "command too long" errors.
const maxInlinePromptLen = 1024

func shouldUnsetInteractiveColorEnv(command string) bool {
	args := shellquote.Split(command)
	if len(args) == 0 {
		return false
	}
	switch filepath.Base(args[0]) {
	case "claude", "codex":
		return true
	default:
		return false
	}
}

func wrapInteractiveColorEnv(command string, unset bool) string {
	if command == "" || !unset {
		return command
	}
	return "env -u CI -u NO_COLOR " + command
}

// buildLaunchCommand computes the full agent command line for a session, writing
// a prompt temp file when the inline prompt would overflow the exec command line.
// Returns the command, the prompt file path (empty when none was written), and
// any error. Shared by ensureFreshSession (box creation) and doRelaunchSession
// (relaunch into a warm box) so both produce an identical agent command.
func buildLaunchCommand(name string, cfg runtime.Config) (fullCommand, promptFile string, err error) {
	fullCommand = cfg.Command
	unsetColorEnv := shouldUnsetInteractiveColorEnv(cfg.Command)
	promptSuffix, _ := codexInitialPrompt(cfg)
	switch {
	case promptSuffix == "":
	case len(promptSuffix) > maxInlinePromptLen:
		// Large prompt — write to temp file and use $(cat ...) expansion inside
		// the tmux session's shell to avoid the protocol limit and prevent the
		// quoted prompt from leaking into the exec command line (which triggers
		// ENAMETOOLONG / exit 126 when the total command overflows kernel
		// argv/exec buffers).
		promptFile, err = writePromptFile(cfg.WorkDir, name, promptSuffix)
		if err != nil {
			return "", "", fmt.Errorf("writing prompt temp file for session %q: %w", name, err)
		}
		fullCommand = longPromptCommand(cfg.Command, cfg.PromptFlag, promptFile)
	case cfg.PromptFlag != "":
		fullCommand += " " + cfg.PromptFlag + " " + promptSuffix
	default:
		fullCommand += " " + promptSuffix
	}
	return wrapInteractiveColorEnv(fullCommand, unsetColorEnv), promptFile, nil
}

// maxPromptArgumentBytes is Linux MAX_ARG_STRLEN, including the terminating NUL.
// A prompt file avoids the shell command limit, but its expansion is still one
// argument to the agent and must fit this limit.
const maxPromptArgumentBytes = 128 * 1024

// codexInitialPrompt folds the startup nudge into Codex's positional startup
// prompt. A positional prompt is Codex's first user turn; sending cfg.Nudge as
// tmux keystrokes immediately after process launch can interrupt that turn while
// MCP servers are still starting, leaving only the short nudge in the durable
// transcript. One argv turn makes the behavioral prime and first task atomic.
// Other providers retain the established separate-nudge behavior. A one-shot
// launch never delivers its nudge (see finishLaunch), so nothing is folded.
func codexInitialPrompt(cfg runtime.Config) (string, bool) {
	if cfg.PromptSuffix == "" || cfg.Nudge == "" || cfg.Lifecycle == runtime.LifecycleOneShot {
		return cfg.PromptSuffix, false
	}
	if cfg.ProviderName != "codex" {
		return cfg.PromptSuffix, false
	}
	prime := shellquote.Split(cfg.PromptSuffix)
	if len(prime) != 1 {
		// PromptSuffix is expected to be one shell-quoted argv element. If a
		// custom provider violates that contract, preserve the old delivery
		// path instead of rewriting ambiguous shell input.
		return cfg.PromptSuffix, false
	}
	// Count the unquoted bytes, including the separator and the terminating NUL.
	// Keep both consumers of this decision on the separate-nudge path when the
	// combined argument cannot be passed to exec.
	if len(prime[0]) > maxPromptArgumentBytes-3 || len(cfg.Nudge) > maxPromptArgumentBytes-3-len(prime[0]) {
		return cfg.PromptSuffix, false
	}
	return shellquote.Quote(prime[0] + "\n\n" + cfg.Nudge), true
}

func ensureFreshSession(ops startOps, name string, cfg runtime.Config) error {
	fullCommand, promptFile, err := buildLaunchCommand(name, cfg)
	if err != nil {
		return err
	}
	err = ops.createSession(name, cfg.WorkDir, fullCommand, cfg.Env)
	if err == nil {
		return nil // created successfully
	}
	if errors.Is(err, ErrNoServer) {
		time.Sleep(50 * time.Millisecond)
		err = ops.createSession(name, cfg.WorkDir, fullCommand, cfg.Env)
		if err == nil {
			return nil
		}
	}
	if !errors.Is(err, ErrSessionExists) {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("creating session: %w", err))
	}

	// FreshOnly: the name was taken after Start's held-name check. Refuse it
	// rather than recycle it, live or dead.
	if cfg.FreshOnly {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name))
	}

	// Session exists but the pane is already dead (e.g. remain-on-exit corpse).
	// Safe to recycle even when ProcessNames are unavailable.
	if !ops.isSessionRunning(name) {
		if err := ops.killSession(name); err != nil {
			return cleanupPromptFileOnError(promptFile, fmt.Errorf("killing dead session: %w", err))
		}
		if err := recreateSessionAfterCleanup(ops, name, cfg.WorkDir, fullCommand, cfg.Env, promptFile); err != nil {
			return cleanupPromptFileOnError(promptFile, fmt.Errorf("creating session after dead-session cleanup: %w", err))
		}
		return nil
	}

	// Session exists — without process names we can't distinguish a zombie
	// from a healthy session, so treat it as a duplicate.
	if len(cfg.ProcessNames) == 0 {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name))
	}

	// We have process names — check if the agent is alive. A liveness read
	// that fails proves nothing about the agent: the name is refused as for
	// a live one, carrying the runtime.ErrRuntimeUnavailable cause, and
	// nothing is killed, as refuseHeldName fails closed.
	running, liveErr := ops.isRuntimeRunning(name, cfg.ProcessNames)
	if liveErr != nil {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("%w: session %q (agent liveness unknown): %w", runtime.ErrSessionExists, name, liveErr))
	}
	if running {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name))
	}

	// Zombie: tmux alive but agent dead. Kill and recreate.
	if err := ops.killSession(name); err != nil {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("killing zombie session: %w", err))
	}
	if err := recreateSessionAfterCleanup(ops, name, cfg.WorkDir, fullCommand, cfg.Env, promptFile); err != nil {
		return cleanupPromptFileOnError(promptFile, fmt.Errorf("creating session after zombie cleanup: %w", err))
	}
	return nil
}

// refuseHeldName is the FreshOnly gate (CONTRACT v5 S1, LL6): a name tmux
// already holds, live or dead, returns runtime.ErrSessionExists, and nothing
// is killed. A failed probe fails closed.
func refuseHeldName(ops startOps, name string) error {
	held, err := ops.hasSession(name)
	if err != nil {
		return fmt.Errorf("checking session %q: %w", name, err)
	}
	if held {
		return fmt.Errorf("%w: session %q", runtime.ErrSessionExists, name)
	}
	return nil
}

func longPromptCommand(command, promptFlag, promptFile string) string {
	quotedPromptFile := shellquote.Quote(promptFile)
	var script string
	if promptFlag != "" {
		script = fmt.Sprintf(`__gc_prompt="$(cat %s && printf .)"; __gc_status=$?; rm -f %s; [ "$__gc_status" -eq 0 ] || exit "$__gc_status"; __gc_prompt="${__gc_prompt%%.}"; exec %s %s "$__gc_prompt"`,
			quotedPromptFile, quotedPromptFile, command, promptFlag)
	} else {
		script = fmt.Sprintf(`__gc_prompt="$(cat %s && printf .)"; __gc_status=$?; rm -f %s; [ "$__gc_status" -eq 0 ] || exit "$__gc_status"; __gc_prompt="${__gc_prompt%%.}"; exec %s "$__gc_prompt"`,
			quotedPromptFile, quotedPromptFile, command)
	}
	return "sh -c " + shellquote.Quote(script)
}

func removePromptFile(promptFile string) error {
	if promptFile == "" {
		return nil
	}
	if err := os.Remove(promptFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing prompt temp file %q: %w", promptFile, err)
	}
	return nil
}

func cleanupPromptFileOnError(promptFile string, err error) error {
	if promptFile == "" || err == nil {
		return err
	}
	if removeErr := removePromptFile(promptFile); removeErr != nil {
		return errors.Join(err, removeErr)
	}
	return err
}

func recreateSessionAfterCleanup(ops startOps, name, workDir, command string, env map[string]string, promptFile string) error {
	err := ops.createSession(name, workDir, command, env)
	if errors.Is(err, ErrNoServer) {
		time.Sleep(50 * time.Millisecond)
		err = ops.createSession(name, workDir, command, env)
	}
	if errors.Is(err, ErrSessionExists) {
		_ = removePromptFile(promptFile)
		return nil // race: another process created it
	}
	return err
}

// writePromptFile writes a shell-quoted prompt string to a temp file for
// the tmux session's shell to read back via $(cat ...). The file contains
// the raw prompt text (unquoted) so shell expansion yields a single argv
// element.
//
// Preferred location is <workDir>/.gc/tmp (visible from inside the worktree
// and cleaned up with the agent's scratch space). A non-empty WorkDir must
// exist and be a directory, because tmux may otherwise start the pane in the
// wrong checkout. If WorkDir is empty, or WorkDir exists but its .gc/tmp path
// is unusable, this falls back to a gc-scoped directory under os.TempDir().
// The fallback is load-bearing: without it a failed MkdirAll used to trigger
// a silent "inline the prompt into the tmux command line" path that produced
// "cannot execute: File name too long" pane deaths for large prompts.
func writePromptFile(workDir, agentName, shellQuotedPrompt string) (string, error) {
	// Strip surrounding single quotes from shell-quoted string.
	raw := shellQuotedPrompt
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		raw = raw[1 : len(raw)-1]
		raw = strings.ReplaceAll(raw, `'\''`, `'`)
	}

	// Try workDir-scoped path first so the prompt file sits next to the
	// session's scratch state. An unusable workDir is not fatal; we still
	// want a valid argv-via-file path to avoid the inline fallback.
	var candidateErrs []error
	if workDir != "" {
		info, err := os.Stat(workDir)
		if err != nil {
			return "", fmt.Errorf("workdir unavailable: %w", err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("workdir %q is not a directory", workDir)
		}
		dir := filepath.Join(workDir, ".gc", "tmp")
		path, err := writePromptToDir(dir, agentName, raw)
		if err == nil {
			return path, nil
		}
		candidateErrs = append(candidateErrs, fmt.Errorf("workdir tmp: %w", err))
	}
	osTmpDir := filepath.Join(os.TempDir(), fmt.Sprintf(".gc-%d", os.Getuid()), "tmux-prompts")
	path, err := writePromptToDir(osTmpDir, agentName, raw)
	if err == nil {
		return path, nil
	}
	candidateErrs = append(candidateErrs, fmt.Errorf("os tmp: %w", err))
	return "", errors.Join(candidateErrs...)
}

// writePromptToDir creates the target directory and writes the prompt to
// a new temp file inside it. Returns the temp file path on success.
func writePromptToDir(dir, agentName, raw string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "prompt-"+agentName+"-*.txt")
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(raw); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return "", errors.Join(err, closeErr)
		}
		if removeErr := os.Remove(f.Name()); removeErr != nil {
			return "", errors.Join(err, removeErr)
		}
		return "", err
	}
	if err := f.Close(); err != nil {
		if removeErr := os.Remove(f.Name()); removeErr != nil {
			return "", errors.Join(err, removeErr)
		}
		return "", err
	}
	return f.Name(), nil
}
