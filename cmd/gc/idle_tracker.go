package main

import (
	"errors"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// idleTracker checks for agents that have been idle longer than their
// configured timeout. Nil means idle checking is disabled (backward
// compatible). Follows the same nil-guard pattern as crashTracker.
//
// Timeouts may be registered two ways:
//   - Per session name (setTimeout) for sessions whose runtime names are
//     stable and knowable at controller startup — mainly configured named
//     sessions like mayor.
//   - Per agent template (setTimeoutForTemplate) for ephemeral pool agents
//     whose runtime session names are bead-derived and minted as work is
//     slung. Static slot enumeration (worker-1, worker-2, ...) does not
//     match those names, so a per-name registration silently misses every
//     pool session.
//
// checkIdle resolves a timeout by checking the session name first and
// falling back to the template — preserving named-session behavior while
// also covering bead-derived pool session names.
type idleTracker interface {
	// checkIdle returns true if the agent has been idle longer than its
	// configured timeout. template is the agent's qualified template name and
	// is used as a fallback lookup when the session name is not registered
	// directly (pool sessions). provider (the builtin family, as
	// sessionProviderFamily resolves it) and transport identify the runtime so
	// the tracker can pick the right idle measurement: every session is
	// measured by sp.GetLastActivity(), and interactive TUIs whose coarse
	// pane-activity clock cannot see idleness (the Claude Code TUI over a
	// non-ACP transport) are additionally measured by a content-based pane
	// scan, either of which can report the session idle.
	checkIdle(sessionName, template, provider, transport string, sp runtime.Provider, now time.Time) bool

	// checkIdleUnder is checkIdle for a session whose idle settings are
	// registered under settingName instead of its own runtime name: a
	// configured named session a requalification renamed in place keeps the
	// bare form's runtime name (lifecycleSessionNameInfo). The timeout and the
	// template-fallback exemption are settingName's; the runtime is observed,
	// and its content-idle anchor kept, under sessionName.
	checkIdleUnder(sessionName, settingName, template, provider, transport string, sp runtime.Provider, now time.Time) bool

	// setTimeout configures the idle timeout for a single session name.
	// Used for sessions whose runtime names are deterministic at startup
	// (configured named sessions). Duration of 0 clears the entry.
	setTimeout(sessionName string, timeout time.Duration)

	// setTimeoutForTemplate configures the idle timeout for every session
	// belonging to an agent template. Used for ephemeral pool agents whose
	// runtime session names carry per-instance bead IDs and cannot be
	// enumerated up front. Duration of 0 clears the entry.
	setTimeoutForTemplate(template string, timeout time.Duration)

	// clearIdleAnchor discards any content-idle accumulation held for a
	// session name. Called when a session is observed dead so a later session
	// reusing the same name (a restarted named session) re-measures its
	// idleness from scratch instead of inheriting its predecessor's anchor,
	// and so anchors for gone sessions do not accumulate over the lifetime of
	// a long-running controller.
	clearIdleAnchor(sessionName string)

	// progressIdleSince observes the session's pane content and reports when
	// its current continuous content-idle run began; ok is false when the
	// session is busy or the observation could not read it as idle. The anchor
	// is kept for every observed session, whether or not it has an
	// idle_timeout, and is separate from the idle_timeout anchor so neither
	// resets the other.
	progressIdleSince(sessionName string, snap runtime.IdleSnapshotProvider, now time.Time) (time.Time, bool)

	// exemptTemplateFallbackForSession prevents one stable session from
	// inheriting the template timeout. Used for mode="always" named sessions
	// that share a template with pool siblings.
	exemptTemplateFallbackForSession(sessionName string)
}

// memoryIdleTracker is the production implementation of idleTracker.
type memoryIdleTracker struct {
	mu                         sync.Mutex
	timeouts                   map[string]time.Duration // session name → idle timeout
	templateTimeouts           map[string]time.Duration // agent template → idle timeout
	templateFallbackExemptions map[string]bool          // session name → skip template fallback
	idleSince                  map[string]time.Time     // session name → start of the current continuous content-idle run
	progressIdleAnchors        map[string]time.Time     // session name → same run, kept for the progress-stall recycle regardless of idle_timeout
}

// newIdleTracker creates an idle tracker. Returns nil if disabled.
// Callers check for nil before using.
func newIdleTracker() *memoryIdleTracker {
	return &memoryIdleTracker{
		timeouts:                   make(map[string]time.Duration),
		templateTimeouts:           make(map[string]time.Duration),
		templateFallbackExemptions: make(map[string]bool),
		idleSince:                  make(map[string]time.Time),
		progressIdleAnchors:        make(map[string]time.Time),
	}
}

func (m *memoryIdleTracker) setTimeout(sessionName string, timeout time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if timeout <= 0 {
		delete(m.timeouts, sessionName)
		return
	}
	m.timeouts[sessionName] = timeout
}

func (m *memoryIdleTracker) setTimeoutForTemplate(template string, timeout time.Duration) {
	if template == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if timeout <= 0 {
		delete(m.templateTimeouts, template)
		return
	}
	m.templateTimeouts[template] = timeout
}

func (m *memoryIdleTracker) clearIdleAnchor(sessionName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.idleSince, sessionName)
	delete(m.progressIdleAnchors, sessionName)
}

func (m *memoryIdleTracker) exemptTemplateFallbackForSession(sessionName string) {
	if sessionName == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.templateFallbackExemptions[sessionName] = true
}

func (m *memoryIdleTracker) checkIdle(sessionName, template, provider, transport string, sp runtime.Provider, now time.Time) bool {
	return m.checkIdleUnder(sessionName, sessionName, template, provider, transport, sp, now)
}

func (m *memoryIdleTracker) checkIdleUnder(sessionName, settingName, template, provider, transport string, sp runtime.Provider, now time.Time) bool {
	m.mu.Lock()
	timeout, ok := m.timeouts[settingName]
	exempt := m.templateFallbackExemptions[settingName]
	if !ok && !exempt && template != "" {
		timeout, ok = m.templateTimeouts[template]
	}
	m.mu.Unlock()
	if !ok || timeout <= 0 {
		return false
	}

	// Interactive TUIs whose coarse pane-activity clock cannot distinguish an
	// idle-but-repainting session from a working one need a content-based idle
	// measurement. The Claude Code TUI over a non-ACP transport continuously
	// repaints its status line, so GetLastActivity stays perpetually fresh and
	// the activity-clock test below never fires — leaving an idle always-on
	// heartbeat awake indefinitely (ga-07mi8). For those sessions, drive an
	// idle-since anchor from a point-in-time pane scan as well, when the
	// runtime can take one.
	//
	// The content clock is ADDITIVE, not a replacement: a negative content
	// observation falls through to the activity clock below. A pane the scan
	// cannot read as idle — a crashed-to-shell session, an overridden prompt
	// that never matches the configured prefix, a snapshot error — would
	// otherwise report "not idle" forever and lose the stale-activity recycle
	// route it has always had. Falling through adds no kill the activity clock
	// did not already make: a genuinely working TUI repaints, so its activity
	// clock stays fresh and the check below stays false.
	if idleTrackerContentClockApplies(provider, transport) {
		if snap, ok := sp.(runtime.IdleSnapshotProvider); ok {
			if m.checkIdleByContent(sessionName, snap, timeout, now) {
				return true
			}
		}
	}

	lastActivity, err := workerSessionTargetLastActivityWithConfig("", nil, sp, nil, sessionName)
	if err != nil || lastActivity.IsZero() {
		return false
	}
	return now.Sub(lastActivity) > timeout
}

// checkIdleByContent drives the per-session idle-since anchor from a
// point-in-time pane scan and reports whether the session has been
// continuously idle longer than timeout. A busy observation resets the anchor,
// and so does an indeterminate one (runtime.ErrIdleIndeterminate: no ready
// prompt on screen), so an anchor never spans a stretch the scan could not read
// as idle; firing clears it so a restarted session re-measures from scratch.
// Any other observation error leaves the anchor untouched — a transient read
// failure must neither reset a long accumulation nor be mistaken for idleness.
func (m *memoryIdleTracker) checkIdleByContent(sessionName string, snap runtime.IdleSnapshotProvider, timeout time.Duration, now time.Time) bool {
	anchor, idle := m.observeIdleRun(m.idleSince, sessionName, snap, now)
	if !idle || now.Sub(anchor) <= timeout {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.idleSince, sessionName)
	return true
}

// observeIdleRun scans the session's pane and advances the content-idle run
// recorded in anchors, returning the run's start and whether the session is
// idle. A busy or indeterminate observation (runtime.ErrIdleIndeterminate)
// ends the run; any other error leaves it untouched and reports not-idle.
func (m *memoryIdleTracker) observeIdleRun(anchors map[string]time.Time, sessionName string, snap runtime.IdleSnapshotProvider, now time.Time) (time.Time, bool) {
	idle, err := snap.SnapshotIdle(sessionName)
	if err != nil && !errors.Is(err, runtime.ErrIdleIndeterminate) {
		return time.Time{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil || !idle {
		delete(anchors, sessionName)
		return time.Time{}, false
	}
	anchor, ok := anchors[sessionName]
	if !ok {
		anchors[sessionName] = now
		anchor = now
	}
	return anchor, true
}

// idleTrackerContentClockApplies reports whether a session needs the
// content-based idle clock in addition to the coarse pane-activity clock: the
// Claude Code TUI over a non-ACP transport. ACP delivers in-process (no
// repainting pane) and non-Claude providers do not hold a continuously
// repainting interactive composer, so their activity clock reflects real
// idleness on its own. This mirrors the identical gate on the nudge path — the
// wait-idle short-circuit in cmd_nudge.go restricts itself to the claude,
// non-ACP transport for the same reason (gco-90ui). family is the session's
// builtin provider family (sessionProviderFamily), so a custom provider with
// base = "builtin:claude" takes the content clock too.
func idleTrackerContentClockApplies(family, transport string) bool {
	return transport != "acp" && family == "claude"
}

func (m *memoryIdleTracker) progressIdleSince(sessionName string, snap runtime.IdleSnapshotProvider, now time.Time) (time.Time, bool) {
	return m.observeIdleRun(m.progressIdleAnchors, sessionName, snap, now)
}

// contentAwareLastActivity returns the time a session last made progress for
// the progress-stall recycle. For a Claude non-ACP session it is the earlier of
// the raw pane-activity time and the start of the session's continuous
// content-idle run: the Claude Code TUI repaints its update-check footer about
// every 30 minutes, which keeps the raw clock fresh for a session idle at its
// prompt, so the raw clock alone never reads as stalled (ga-g9n7ov). The
// activity-clock half of checkIdle is defeated the same way for these
// sessions; its content clock (checkIdleByContent) covers it. Every other
// session, and any observation that is busy, erroring or unavailable, keeps
// the raw activity time, so an unknown snapshot never makes a session look
// stalled. A zero raw time stays zero (unknown).
func contentAwareLastActivity(it idleTracker, sessionName, provider, transport string, sp runtime.Provider, raw, now time.Time) time.Time {
	if it == nil || !idleTrackerContentClockApplies(provider, transport) {
		return raw
	}
	snap, ok := sp.(runtime.IdleSnapshotProvider)
	if !ok {
		return raw
	}
	since, idle := it.progressIdleSince(sessionName, snap, now)
	if !idle || raw.IsZero() || !since.Before(raw) {
		return raw
	}
	return since
}
