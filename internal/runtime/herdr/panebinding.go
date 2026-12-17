package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ── pane binding: the stable agent handle under herdr ≥0.7.4 ─────────────────
//
// herdr ≥0.7.4 clears an agent's *name* from its registry when the pane
// occupant exits, is released, or is replaced. On 0.7.5 that is by design —
// `agent start` detects the launched TUI and a cleared name means the agent
// exited — but it also means every name-keyed lookup can go dark while the
// session's pane lives on (raw shell sessions are never registered at all).
// Reading a live session as absent is the spawn storm: IsRunning goes false,
// the reconciler re-Starts every tick, and each wrongful Start leaks a pane.
// The *pane id* is the stable handle, so Start persists it (plus the launch
// mode) in the metadata sidecar and every name→pane resolution falls back to
// it, probed live before it is trusted (pane ids recycle).

// Sidecar keys for the placement herdr assigned at Start. Namespaced away from
// the GC_* env keys seedMetaFromEnv mirrors into the same store.
const (
	metaBoundPane      = "GC_HERDR_PANE_ID"
	metaBoundTab       = "GC_HERDR_TAB_ID"
	metaBoundWorkspace = "GC_HERDR_WORKSPACE_ID"
	metaBoundShellPID  = "GC_HERDR_SHELL_PID"
	metaBoundShellID   = "GC_HERDR_SHELL_START_IDENTITY"
	metaBoundMode      = "GC_HERDR_LAUNCH_MODE"
	// metaBoundName holds the exact session name (sidecar directories use the
	// sanitized form, which is lossy), so ListRunning can enumerate bound
	// sessions that herdr's registry does not know about.
	metaBoundName = "GC_HERDR_SESSION_NAME"
	// metaBoundAt holds the unix-seconds timestamp of the binding, so the
	// exited-agent reap can distinguish a pane whose agent is still being
	// launched (fresh binding) from one whose agent exited (old binding).
	metaBoundAt = "GC_HERDR_BOUND_AT"
)

// bindingLaunchGrace is how long after binding a pane may sit at a bare
// shell prompt in bindModeAgent before it reads as "agent exited" and is
// reaped. Sized past the whole launch window (shell readiness wait +
// herdr's agent-start timeout + busy retries), so an in-flight Start's
// provisionally bound pane is never closed from under it.
const bindingLaunchGrace = 3 * time.Minute

// Launch modes persisted at metaBoundMode. They pick the liveness rule for
// the binding fallback: a registered agent (bindModeAgent) whose pane is back
// at a bare shell prompt has exited — its pane still resolves so Stop can
// close it, but the session is not running; a raw/bare shell session
// (bindModeShell) runs as long as its pane exists, because `exec /bin/sh -c`
// panes die with their command.
const (
	bindModeAgent = "agent"
	bindModeShell = "shell"
)

// paneProbe is what probing a bound pane learned: whether the pane still
// exists, and whether something beyond the pane's own shell is in the
// foreground (a foreground process with a pid other than the shell's).
type paneProbe struct {
	Exists bool
	Busy   bool
}

// paneLookupOps are the operations resolveBinding needs, injected as closures
// so the resolution decision is unit-testable without a live herdr server
// (mirrors agentStartOps).
type paneLookupOps struct {
	// getAgent is the name-keyed registry lookup (fast path while the name lives).
	getAgent func() (agentInfo, bool, error)
	// boundPane reads the sidecar pane binding ("" when absent).
	boundPane func() string
	// boundMode reads the persisted launch mode ("" on pre-upgrade bindings).
	boundMode func() string
	// boundAge reports how long ago the binding was persisted (a very large
	// value when unknown, so pre-upgrade bindings are still reapable).
	boundAge func() time.Duration
	// reapPane closes an exited agent's leftover pane. A pane herdr answers
	// is already gone counts as closed; any other failure is returned.
	reapPane func(paneID string) error
	// probePane inspects the bound pane. A zero probe with nil error means
	// herdr confirmed the pane gone; a non-nil error means the probe itself
	// failed (transport), which proves nothing either way.
	// The second result is the root PID from that same process-info read.
	probePane func(paneID string) (paneProbe, int, error)
	// ownership checks the incarnation of the root returned by probePane.
	ownership func(rootPID int) (rootOwnership, error)
	// clearBinding drops a binding whose pane herdr confirmed gone, so a
	// recycled pane id can never resurrect a dead session.
	clearBinding func()
}

// bindingState is what classifyBinding concluded about a session's pane.
type bindingState int

const (
	// bindingAbsent: no pane belongs to the session (the zero value).
	bindingAbsent bindingState = iota
	// bindingLive: the session runs in its pane.
	bindingLive
	// bindingLaunching: an agent pane idle at a prompt inside the launch
	// grace; the pane resolves but the session is not running yet.
	bindingLaunching
	// bindingMismatch: the pane exists but its root is not the process the
	// binding was made for (a restored shell). The pane resolves, so Stop and
	// the other name-keyed ops still reach it, but the session is not in it.
	bindingMismatch
)

// classifyBinding resolves a session name to its herdr pane id and a binding
// state: registry name lookup first (a live name is a running agent), then the
// sidecar pane binding, trusted only after a live probe. A binding whose pane
// is confirmed gone is cleared and resolves absent; a transport failure on
// either tier surfaces as an error and clears nothing, so the next resolution
// still finds the pane.
//
// What a live pane means depends on the launch mode. A registered agent
// (bindModeAgent) runs while its pane is busy; at a bare shell prompt past the
// launch grace it EXITED — under tmux the pane would have died with the
// process, so it is reaped here (pane closed, binding cleared): nothing else
// ever reaps it for an ephemeral wisp, whose unique tab label sees no future
// Start and whose not-running verdict means no Stop — one leaked shell pane per
// completed wisp otherwise. Within the grace the pane resolves untouched (an
// in-flight Start provisionally bound it). A shell-mode session IS its pane's
// root process, so the incarnation of that root decides, busy or idle: herdr
// restores every pane as a fresh shell after a server restart, and adopting
// that shell would report a session that is not there. A root that is not the
// bound incarnation is bindingMismatch; a root whose identity cannot be read
// is an error wrapping errRootIdentityUnknown; a binding with no usable
// identity keeps the verdict it had before ownership existed. Neither case
// clears, reaps or closes anything.
func classifyBinding(ops paneLookupOps) (paneID string, state bindingState, err error) {
	a, ok, err := ops.getAgent()
	if err != nil {
		return "", bindingAbsent, err
	}
	if ok && a.PaneID != "" {
		return a.PaneID, bindingLive, nil
	}
	pane := strings.TrimSpace(ops.boundPane())
	if pane == "" {
		return "", bindingAbsent, nil
	}
	probe, rootPID, err := ops.probePane(pane)
	if err != nil {
		return "", bindingAbsent, err
	}
	if !probe.Exists {
		ops.clearBinding()
		return "", bindingAbsent, nil
	}
	if ops.boundMode() == bindModeShell {
		return classifyShellPane(ops, pane, rootPID)
	}
	return classifyAgentPane(ops, pane, probe)
}

// classifyShellPane decides a shell-mode pane by root ownership.
func classifyShellPane(ops paneLookupOps, pane string, rootPID int) (string, bindingState, error) {
	own, err := ops.ownership(rootPID)
	if err != nil {
		return "", bindingAbsent, err
	}
	if own == rootMismatch {
		return pane, bindingMismatch, nil
	}
	return pane, bindingLive, nil
}

// classifyAgentPane decides an agent-mode pane by busy state and launch grace.
func classifyAgentPane(ops paneLookupOps, pane string, probe paneProbe) (string, bindingState, error) {
	if probe.Busy {
		return pane, bindingLive, nil
	}
	if ops.boundAge() > bindingLaunchGrace {
		if err := ops.reapPane(pane); err != nil {
			return "", bindingAbsent, fmt.Errorf("reaping exited agent pane %s: %w", pane, err)
		}
		ops.clearBinding()
		return "", bindingAbsent, nil
	}
	return pane, bindingLaunching, nil
}

// resolveBinding is classifyBinding reduced to a pane id and whether the
// session runs in it.
func resolveBinding(ops paneLookupOps) (paneID string, running bool, err error) {
	pane, state, err := classifyBinding(ops)
	return pane, state == bindingLive, err
}

// bindPlacement persists the placement herdr assigned this agent plus its
// launch mode, so every later name-keyed op survives the name clear. Called
// by Start after the agent (fresh or adopted) is up; Stop's clearMeta
// removes it.
func (p *Provider) bindPlacement(name string, info agentInfo, mode string) error {
	identity := p.boundPaneIdentity(context.Background(), info.PaneID)
	// The pid and start identity are one pair naming the pane's current root.
	// Drop the old pair before writing the new pane, so no reader ever sees an
	// old pair beside a new pane (a stale pair is a permanent false mismatch).
	// A capture that failed leaves the binding without a pair: unverified.
	for _, key := range []string{metaBoundShellPID, metaBoundShellID} {
		if err := p.RemoveMeta(name, key); err != nil {
			return err
		}
	}
	values := map[string]string{
		metaBoundPane:      info.PaneID,
		metaBoundTab:       info.TabID,
		metaBoundWorkspace: info.WorkspaceID,
		metaBoundMode:      mode,
		metaBoundName:      name,
		metaBoundAt:        strconv.FormatInt(time.Now().Unix(), 10),
	}
	for key, val := range values {
		if val == "" {
			continue
		}
		if err := p.SetMeta(name, key, val); err != nil {
			return err
		}
	}
	for key, val := range identity {
		if err := p.SetMeta(name, key, val); err != nil {
			return err
		}
	}
	return nil
}

// clearPaneBinding drops the persisted placement (not the whole sidecar — the
// session identity keys stay for the reconciler). Idempotent.
func (p *Provider) clearPaneBinding(name string) {
	_ = p.RemoveMeta(name, metaBoundPane)
	_ = p.RemoveMeta(name, metaBoundTab)
	_ = p.RemoveMeta(name, metaBoundWorkspace)
	_ = p.RemoveMeta(name, metaBoundShellPID)
	_ = p.RemoveMeta(name, metaBoundShellID)
	_ = p.RemoveMeta(name, metaBoundMode)
	_ = p.RemoveMeta(name, metaBoundName)
	_ = p.RemoveMeta(name, metaBoundAt)
}

type boundSession struct {
	name string
	pane string
	tab  string
	mode string
}

// boundSessions enumerates sessions with a live-looking sidecar binding, for
// ListRunning and registry-name resolution to merge with herdr's registry —
// which never sees raw shell sessions and can also auto-name a bound pane by
// detected agent kind.
func (p *Provider) boundSessions() []boundSession {
	entries, err := os.ReadDir(p.metaDir)
	if err != nil {
		return nil
	}
	var sessions []boundSession
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(p.metaDir, e.Name())
		name, err := readMetaFile(filepath.Join(dir, sanitize(metaBoundName)))
		if err != nil || name == "" {
			continue
		}
		pane, err := readMetaFile(filepath.Join(dir, sanitize(metaBoundPane)))
		if err != nil || pane == "" {
			continue
		}
		tab, _ := readMetaFile(filepath.Join(dir, sanitize(metaBoundTab)))
		mode, _ := readMetaFile(filepath.Join(dir, sanitize(metaBoundMode)))
		sessions = append(sessions, boundSession{name: name, pane: pane, tab: tab, mode: mode})
	}
	return sessions
}

// rawFill is one candidate attribution: the unnamed listing entry on pane is
// the pane of the bound gc session. A candidate attributes nothing by itself;
// callers prove it with ownedBinding first.
type rawFill struct {
	pane    string
	session string
}

// rawFillCandidates is the pure candidate stage for Raw-launched sessions,
// which herdr lists without a registry name. An unnamed listing entry becomes a
// candidate for session S only when all of these hold:
//   - S's sidecar launch mode is shell (agent mode registers a name, and an
//     empty or unknown mode is a pre-upgrade binding);
//   - the entry's pane id is non-empty, listed exactly once, and claimed by
//     exactly one binding of any mode;
//   - the sidecar tab and the listed tab do not both exist and differ;
//   - no named entry holds herdrAgentName(S) (a registry name wins), and no
//     other candidate folds to the same registry name.
//
// Candidates come back in listing order. Nothing here touches herdr or the
// sidecar, so a caller proves each one before trusting it.
func rawFillCandidates(agents []agentInfo, bound []boundSession) []rawFill {
	claimants := make(map[string][]boundSession, len(bound))
	for _, b := range bound {
		claimants[b.pane] = append(claimants[b.pane], b)
	}
	listed := make(map[string]int, len(agents))
	named := make(map[string]bool, len(agents))
	for _, a := range agents {
		listed[a.PaneID]++
		if a.Name != "" {
			named[a.Name] = true
		}
	}
	var fills []rawFill
	folded := make(map[string]int)
	for _, a := range agents {
		if a.Name != "" || a.PaneID == "" || listed[a.PaneID] != 1 || len(claimants[a.PaneID]) != 1 {
			continue
		}
		b := claimants[a.PaneID][0]
		key := herdrAgentName(b.name)
		if b.mode != bindModeShell || named[key] || (b.tab != "" && a.TabID != "" && b.tab != a.TabID) {
			continue
		}
		fills = append(fills, rawFill{pane: a.PaneID, session: b.name})
		folded[key]++
	}
	return slices.DeleteFunc(fills, func(f rawFill) bool { return folded[herdrAgentName(f.session)] > 1 })
}

// ownedBinding reports whether the session behind ops still owns pane: its
// sidecar names the pane, herdr still has the pane, and the pane's current
// root is the process incarnation the binding was made for. Everything else
// (another pane, a gone pane, a probe or identity error, a binding without a
// usable identity, a different root) is false. It is a read: it never clears
// the binding or closes the pane.
func ownedBinding(ops paneLookupOps, pane string) bool {
	if pane == "" || strings.TrimSpace(ops.boundPane()) != pane {
		return false
	}
	probe, rootPID, err := ops.probePane(pane)
	if err != nil || !probe.Exists {
		return false
	}
	own, err := ops.ownership(rootPID)
	return err == nil && own == rootOwned
}

// boundSessionNames preserves the older enumeration shape for callers that
// only need the gc session names.
func (p *Provider) boundSessionNames() []string {
	sessions := p.boundSessions()
	names := make([]string, 0, len(sessions))
	for _, s := range sessions {
		names = append(names, s.name)
	}
	return names
}

// readMetaFile reads one sidecar value ("" when absent).
func readMetaFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// probePane inspects a bound pane via `pane process-info`. herdr answering
// not-found is a confirmed-gone (zero probe, nil error); any other failure is
// a transport error that proves nothing.
func (p *Provider) probePane(ctx context.Context, paneID string) (paneProbe, error) {
	probe, _, err := p.probePaneRoot(ctx, paneID)
	return probe, err
}

// probePaneRoot returns the probe and its root PID from one process-info read.
func (p *Provider) probePaneRoot(ctx context.Context, paneID string) (paneProbe, int, error) {
	shellPID, fg, err := p.c.processInfo(ctx, paneID)
	if err != nil {
		if strings.Contains(err.Error(), "not_found") || strings.Contains(err.Error(), "not found") {
			return paneProbe{}, 0, nil
		}
		return paneProbe{}, 0, err
	}
	probe, err := p.shellProbe(shellPID, fg)
	return probe, shellPID, err
}

// interactiveShells are the interactive shells a fresh pane idles in; a pane
// whose root foreground process is one of these (and nothing else runs) is at
// a bare prompt.
var interactiveShells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true,
	"ksh": true, "tcsh": true, "csh": true,
}

// paneProbeFrom folds process-info into the probe verdict. Busy means the
// pane is running something beyond an interactive shell prompt: a foreground
// process other than the root (a launched agent or a shell job), or a root
// that is no longer a shell at all (`exec`'d commands replace it, keeping its
// pid). This is the version-robust "is the session still in there" signal —
// matching configured process names is not (claude ≥2.1.x reports comm as
// its bare version string).
func paneProbeFrom(shellPID int, fg []proc) paneProbe {
	probe := paneProbe{Exists: shellPID != 0}
	for _, pr := range fg {
		if pr.PID == 0 {
			continue
		}
		if pr.PID != shellPID || !interactiveShells[strings.TrimPrefix(pr.Name, "-")] {
			probe.Busy = true
			break
		}
	}
	return probe
}

// paneRunsCommand reports whether a pane's foreground holds the launched
// `/bin/sh -c <raw>` wrapper (exec preserves argv) — the positive signal that
// a typed raw launch actually executed, immune to the shell-init children a
// fresh pane runs first.
func paneRunsCommand(fg []proc, raw string) bool {
	for _, pr := range fg {
		if len(pr.Argv) >= 3 && strings.HasSuffix(pr.Argv[0], "sh") && pr.Argv[1] == "-c" && pr.Argv[2] == raw {
			return true
		}
	}
	return false
}

// paneRootReplaced reports whether the pane's root process (pid == shellPID)
// is visible in the foreground and is no longer an interactive shell — a raw
// launch that exec'd straight through the `/bin/sh -c` wrapper (e.g.
// `exec sleep 120`). Shell-init children keep the root a shell, so they never
// read as replaced.
func paneRootReplaced(shellPID int, fg []proc) bool {
	for _, pr := range fg {
		if pr.PID == shellPID {
			return !interactiveShells[strings.TrimPrefix(pr.Name, "-")]
		}
	}
	return false
}

// lookupOps wires paneLookupOps for a session name.
func (p *Provider) lookupOps(ctx context.Context, name string) paneLookupOps {
	meta := func(key string) string {
		v, err := p.GetMeta(name, key)
		if err != nil {
			return ""
		}
		return v
	}
	return paneLookupOps{
		getAgent:  func() (agentInfo, bool, error) { return p.c.getAgent(ctx, herdrAgentName(name)) },
		boundPane: func() string { return meta(metaBoundPane) },
		boundMode: func() string { return strings.TrimSpace(meta(metaBoundMode)) },
		boundAge: func() time.Duration {
			ts, err := strconv.ParseInt(strings.TrimSpace(meta(metaBoundAt)), 10, 64)
			if err != nil || ts <= 0 {
				return time.Duration(1<<62) * time.Nanosecond // unknown: treat as ancient (pre-upgrade binding)
			}
			return time.Since(time.Unix(ts, 0))
		},
		probePane: func(paneID string) (paneProbe, int, error) { return p.probePaneRoot(ctx, paneID) },
		ownership: func(rootPID int) (rootOwnership, error) {
			pid, _ := strconv.Atoi(strings.TrimSpace(meta(metaBoundShellPID)))
			stored := paneRoot{PID: pid, Start: strings.TrimSpace(meta(metaBoundShellID))}
			return classifyRoot(stored, rootPID, func(pid int) (string, error) { return processIdentity(pid) })
		},
		reapPane:     func(paneID string) error { return p.closeExitedPane(ctx, paneID) },
		clearBinding: func() { p.clearPaneBinding(name) },
	}
}

// proveBinding is ownedBinding for the named session, bounded by ctx.
func (p *Provider) proveBinding(ctx context.Context, name, pane string) bool {
	return ownedBinding(p.lookupOps(ctx, name), pane)
}

// closeExitedPane closes an exited agent's leftover pane. A pane herdr answers
// is already gone counts as closed.
func (p *Provider) closeExitedPane(ctx context.Context, paneID string) error {
	if err := p.c.closePane(ctx, paneID); err != nil && !paneGone(err) {
		return err
	}
	return nil
}
