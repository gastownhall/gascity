package main

import (
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// WakeReason describes why a session should be awake.
// Computed fresh each reconciler tick — never stored.
type WakeReason string

const (
	// WakeConfig means a pool slot is within the config-driven desired count.
	WakeConfig WakeReason = "config"
	// WakeCreate means the session has an explicit create/start claim that the
	// reconciler still needs to satisfy.
	WakeCreate WakeReason = "create"
	// WakeSession keeps an active interactive session running when idle sleep
	// is disabled for that session.
	WakeSession WakeReason = "session"
	// WakeKeepWarm keeps an interactive session warm for its post-detach
	// grace window before it becomes eligible for idle sleep.
	WakeKeepWarm WakeReason = "keep-warm"
	// WakeAttached means a user terminal is connected to the session.
	WakeAttached WakeReason = "attached"
	// WakeWait means a durable wait is ready for this session continuation.
	WakeWait WakeReason = "wait"
	// WakeWork means the session has hooked/open beads (Phase 4).
	WakeWork WakeReason = "work"
	// WakePending means the session is blocked on a structured interaction.
	WakePending WakeReason = "pending"
	// WakePin means pin_awake is set as a durable explicit wake reason.
	WakePin WakeReason = "pin"
)

// ExecSpec defines a validated command for process creation.
// Command is NEVER a shell string — always structured argv.
type ExecSpec struct {
	// Path is the absolute path to the executable.
	Path string
	// Args are the command arguments (no shell interpolation).
	Args []string
	// Env are environment variables for the process.
	Env map[string]string
	// WorkDir is the validated working directory.
	WorkDir string
}

// drainState tracks an in-progress async drain. Ephemeral (in-memory only).
// Lost on controller crash — safe because NDI reconverges.
type drainState struct {
	startedAt  time.Time
	deadline   time.Time
	reason     string // "idle", "pool-excess", "config-drift", "user"
	generation int    // generation at drain start — fence for Stop
	// basis is the row the drain began on: its stop-pending mark and its
	// timeout kill act only while the row still carries the basis's facts
	// (sessionpkg.FactsLegacyStopPending).
	basis    sessionpkg.Decided
	ackSet   bool // true after GC_DRAIN_ACK has been set by the reconciler
	followUp bool // true when the controller should trigger one more immediate tick
}

// idleProbeState tracks an async WaitForIdle probe for interactive idle sleep.
// It stays in-memory only and is consumed on a later reconciler tick.
type idleProbeState struct {
	ready       bool
	success     bool
	completedAt time.Time
}

// drainTracker manages in-memory drain states for all sessions.
type drainTracker struct {
	mu               sync.Mutex
	drains           map[string]*drainState          // session bead ID -> drain state
	idleProbes       map[string]*idleProbeState      // session bead ID -> async idle probe
	resetStalls      map[string]bool                 // session bead ID -> reset stall event emitted
	zombieCrashes    map[string]bool                 // session bead ID -> zombie-process session.crashed event emitted
	corpseCrashes    map[string]string               // session bead ID -> dead-object key whose dead-pane session.crashed was decided
	suspendDeferrals map[string]int                  // session bead ID -> consecutive ticks a named session has been suspend-drain-eligible with its spec absent (#3630)
	liveClaimVetoes  map[string]string               // session bead ID -> claimed work bead ID whose live claim last vetoed a demand-class drain (log-once dedupe)
	drainSkips       map[drainSkipKey]*drainSkipMark // session bead ID + condition kind -> last printed line (log-on-transition dedupe; session_drain_skip_log.go)
	idleProbeCursor  int
}

func newDrainTracker() *drainTracker {
	return &drainTracker{
		drains:           make(map[string]*drainState),
		idleProbes:       make(map[string]*idleProbeState),
		resetStalls:      make(map[string]bool),
		zombieCrashes:    make(map[string]bool),
		corpseCrashes:    make(map[string]string),
		suspendDeferrals: make(map[string]int),
		liveClaimVetoes:  make(map[string]string),
	}
}

func (dt *drainTracker) get(beadID string) *drainState {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.drains[beadID]
}

func (dt *drainTracker) set(beadID string, ds *drainState) {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	dt.drains[beadID] = ds
}

func (dt *drainTracker) remove(beadID string) {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.drains, beadID)
	delete(dt.suspendDeferrals, beadID)
}

// bumpSuspendDeferral increments and returns the consecutive-tick count for a
// named session that is suspend-drain-eligible because its configured spec is
// absent this tick. The reconciler requires namedSuspendConfirmTicks confirming
// ticks before actually draining, so a transient namedSessionSpecs enumeration
// collapse during boot (the spec vanishes for one tick and reappears) does not
// spuriously drain a named session and lose its in-session context (#3630).
func (dt *drainTracker) bumpSuspendDeferral(beadID string) int {
	if dt == nil {
		return 0
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.suspendDeferrals == nil {
		dt.suspendDeferrals = make(map[string]int)
	}
	dt.suspendDeferrals[beadID]++
	return dt.suspendDeferrals[beadID]
}

// noteLiveClaimVeto records that a live claim (claimID) vetoed a demand-class
// drain of the session and reports whether this is a new sighting — the first
// veto for the session, or a veto by a different claim. Callers log only on a
// new sighting, because the vetoed decider re-runs every tick.
func (dt *drainTracker) noteLiveClaimVeto(beadID, claimID string) bool {
	if dt == nil {
		return true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.liveClaimVetoes == nil {
		dt.liveClaimVetoes = make(map[string]string)
	}
	if prev, ok := dt.liveClaimVetoes[beadID]; ok && prev == claimID {
		return false
	}
	dt.liveClaimVetoes[beadID] = claimID
	return true
}

// clearLiveClaimVeto forgets a session's live-claim veto once the claim is no
// longer held, so a later claim logs again.
func (dt *drainTracker) clearLiveClaimVeto(beadID string) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.liveClaimVetoes, beadID)
}

// clearSuspendDeferral resets the deferral counter once a named session's spec
// is present again (preserved or desired), so a later genuine removal starts a
// fresh confirmation window rather than draining on its first absent tick.
func (dt *drainTracker) clearSuspendDeferral(beadID string) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.suspendDeferrals, beadID)
}

func (dt *drainTracker) all() map[string]*drainState {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	cp := make(map[string]*drainState, len(dt.drains))
	for k, v := range dt.drains {
		cp[k] = v
	}
	return cp
}

func (dt *drainTracker) consumeFollowUpTick() bool {
	if dt == nil {
		return false
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()

	needed := false
	for _, ds := range dt.drains {
		if ds == nil || !ds.followUp {
			continue
		}
		ds.followUp = false
		needed = true
	}
	return needed
}

func (dt *drainTracker) idleProbe(beadID string) (idleProbeState, bool) {
	if dt == nil {
		return idleProbeState{}, false
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	probe, ok := dt.idleProbes[beadID]
	if !ok || probe == nil {
		return idleProbeState{}, false
	}
	return *probe, true
}

func (dt *drainTracker) startIdleProbe(beadID string) *idleProbeState {
	if dt == nil {
		return nil
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if _, exists := dt.idleProbes[beadID]; exists {
		return nil
	}
	probe := &idleProbeState{}
	dt.idleProbes[beadID] = probe
	return probe
}

func (dt *drainTracker) finishIdleProbe(beadID string, probe *idleProbeState, success bool, completedAt time.Time) {
	if dt == nil || probe == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	current, ok := dt.idleProbes[beadID]
	if !ok || current == nil || current != probe {
		return
	}
	current.ready = true
	current.success = success
	current.completedAt = completedAt
}

func (dt *drainTracker) clearIdleProbe(beadID string) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.idleProbes, beadID)
}

func (dt *drainTracker) markResetStall(beadID string) bool {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.resetStalls[beadID] {
		return false
	}
	dt.resetStalls[beadID] = true
	return true
}

func (dt *drainTracker) clearResetStall(beadID string) {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.resetStalls, beadID)
}

// markZombieCrash reports whether this is the first zombie-process detection
// (tmux session present, expected runtime process dead) for beadID since the
// last time it recovered (clearZombieCrash). It returns true (and records the
// mark) on the first call, then false on every subsequent call until cleared
// — mirrors markResetStall's dedup shape so the reconciler emits one
// session.crashed event per zombie episode instead of re-firing every tick
// (#5355: 299 identical events over ~5h for one wedged session).
func (dt *drainTracker) markZombieCrash(beadID string) bool {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.zombieCrashes[beadID] {
		return false
	}
	if dt.zombieCrashes == nil {
		dt.zombieCrashes = make(map[string]bool)
	}
	dt.zombieCrashes[beadID] = true
	return true
}

// clearZombieCrash resets the zombie-crash dedup mark once a session is
// observed alive again, so a later genuine zombie episode is treated as new.
func (dt *drainTracker) clearZombieCrash(beadID string) {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.zombieCrashes, beadID)
}

// markCorpseCrash reports whether deadObject is a dead runtime object of
// beadID not yet decided, and marks it decided: one dead-pane
// session.crashed per death, however many ticks observe the same corpse. A
// later object dying is a new key. A nil tracker marks nothing and answers
// true.
func (dt *drainTracker) markCorpseCrash(beadID, deadObject string) bool {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.corpseCrashes[beadID] == deadObject {
		return false
	}
	if dt.corpseCrashes == nil {
		dt.corpseCrashes = make(map[string]string)
	}
	dt.corpseCrashes[beadID] = deadObject
	return true
}

// clearCorpseCrash forgets beadID's decided dead object once the row is
// observed alive again.
func (dt *drainTracker) clearCorpseCrash(beadID string) {
	if dt == nil || strings.TrimSpace(beadID) == "" {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.corpseCrashes, beadID)
}

// Reconciler tuning defaults.
const (
	// stabilityThreshold is how long a session must survive after wake
	// before it's considered stable (not a rapid exit / crash).
	stabilityThreshold = 30 * time.Second

	// defaultMaxWakesPerTick mirrors config.DefaultMaxWakesPerTick (kept
	// here so tests and non-config call sites don't need to take a
	// dependency on internal/config just for the default). Configurable
	// per city via [daemon].max_wakes_per_tick; see issue #772.
	defaultMaxWakesPerTick = config.DefaultMaxWakesPerTick

	// defaultTickBudget is the wall-clock budget per reconciler tick.
	// Remaining work is deferred to the next tick.
	defaultTickBudget = 5 * time.Second

	// orphanGraceTicks is how many ticks an unmatched running session
	// survives before being killed. Prevents killing sessions that are
	// slow to register their beads.
	orphanGraceTicks = 3

	// namedSuspendConfirmTicks is how many consecutive reconciler ticks a
	// named session must be observed as suspend-drain-eligible (its configured
	// spec absent from the desired set) before it is actually drained. A
	// namedSessionSpecs enumeration collapse during boot can drop a spec for a
	// single tick and restore it on the next; suspend-class drains are
	// revertible, so a 1-tick confirmation buffer is safe and cheap and
	// prevents spurious context-losing respawns (#3630).
	namedSuspendConfirmTicks = 2

	// defaultDrainTimeout is the default time allowed for graceful drain
	// before force-stopping a session.
	defaultDrainTimeout = 5 * time.Minute

	// defaultQuarantineDuration is how long a session is quarantined
	// after exceeding max wake failures.
	defaultQuarantineDuration = 5 * time.Minute

	// defaultRateLimitQuarantineDuration is how long to hold a session when
	// the pane shows a provider rate-limit screen. This is intentionally
	// longer than crash-loop quarantine because immediate retries cannot help;
	// 30m limits noisy respawn cycles for common minute-scale provider limits
	// while still re-detecting and re-quarantining during longer windows.
	defaultRateLimitQuarantineDuration = 30 * time.Minute

	// defaultMaxWakeAttempts is how many consecutive wake failures before
	// quarantine.
	defaultMaxWakeAttempts = 5

	// defaultStartupBackoffBase and defaultStartupBackoffCap bound the retry
	// cadence for a session whose cold start keeps failing. The FIRST failure
	// gets no hold at all — a single transient spawn flake must still retry on
	// the next tick — and from the second the hold doubles from the base up to
	// the cap. Without this the reconciler retried a wedged start every ~65s
	// forever: 2,306 identical cold_start_timeout failures over 42 hours, at
	// 53-56/hour, with no backoff and no give-up (sr-xf2xj).
	//
	// The cap is deliberately a ceiling on the RATE, not a permanent stop.
	// Both observed incidents ended with a start that simply succeeded on the
	// unchanged path (attempt 2,307 after 42h; attempt 6 after 5min), so a
	// hard "never retry again" would have blocked a recovery that did in fact
	// happen. At the cap a wedged template costs two start attempts an hour
	// instead of 55, and the escalation alert has already fired.
	defaultStartupBackoffBase = 30 * time.Second
	defaultStartupBackoffCap  = 30 * time.Minute

	// rateLimitPeekLines is the amount of pane scrollback inspected before a
	// rapid dead process is classified as a crash. Known provider rate-limit
	// screens are short, so 120 lines favors robust detection over shaving a
	// cheap pane read.
	rateLimitPeekLines = 120

	// stalledSessionDialogDismissMaxAttempts bounds how many reconcile ticks
	// of one progress stall may dismiss a blocking dialog instead of letting
	// the stall gates decide. A dismissal that takes leaves the dialog gone,
	// so the budget is spent only on a dialog that keeps coming back; once it
	// is spent no more keys are sent and the session is not parked forever.
	stalledSessionDialogDismissMaxAttempts = 3

	// dialogDismissAttemptsMetadataKey keeps the dismissals of the current
	// stall on the session row, so the budget above survives the stateless
	// per-tick reconciler. It is reset once the session progresses.
	dialogDismissAttemptsMetadataKey = "dialog_dismiss_attempts"

	// crashEventPaneOutputMaxLines bounds the pane capture embedded in a
	// session.crashed event's Message field. Classifiers need the full
	// rateLimitPeekLines capture, but the event log does not: an unbounded
	// zombie-detection message repeated every tick turned a detect-loop into
	// a ~50MB events.jsonl bloat incident (#5355, ~6.6KB x 299 for one
	// session alone). 24 lines (first 12 + last 12) is enough context to
	// diagnose without embedding the whole pane.
	crashEventPaneOutputMaxLines = 24

	// churnProductivityThreshold is how long a session must run to be
	// considered productive. Sessions that survive past stabilityThreshold
	// but die before this threshold are "churning" — alive long enough to
	// not count as a rapid crash, but too short to do useful work. This
	// catches the context exhaustion death spiral where gc prime gets
	// re-injected every ~60-90s.
	churnProductivityThreshold = 5 * time.Minute

	// defaultMaxChurnCycles is how many consecutive non-productive
	// wake→die cycles before quarantine. Three cycles means the session
	// failed to be productive three times in a row.
	defaultMaxChurnCycles = 3
)
