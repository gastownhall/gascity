package runtime

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Fake is an in-memory [Provider] for testing. It records all calls
// (spy) and simulates session state (fake). Safe for concurrent use.
//
// When broken is true (via [NewFailFake]), all mutating operations return
// an error and IsRunning always returns false. Calls are still recorded.
type Fake struct {
	mu               sync.Mutex
	sessions         map[string]Config            // live sessions
	meta             map[string]map[string]string // session → key → value
	Calls            []Call                       // recorded calls in order
	broken           bool                         // when true, all ops fail
	OrphanedRuntimes map[string]LiveRuntime       // session ID → untracked live runtime
	// ExtraRuntimes are additional scan hits returned verbatim by
	// FindRuntimesBySessionID, with no field forced. A real process-table scan
	// reports SEVERAL roots for one session id — the pane plus anything that
	// merely inherited GC_SESSION_ID and later reparented to init (the
	// managed-Dolt scope watchdog, a detached supervisor). Those are reported
	// IsTracked=true, because the tmux scanner keys tracked-ness by session id,
	// so they cannot be modeled through OrphanedRuntimes, whose contract is that
	// its entries are untracked orphans.
	ExtraRuntimes    []LiveRuntime
	Zombies          map[string]bool      // sessions with dead agent processes
	Attached         map[string]bool      // sessions with attached terminals
	AttachedSequence map[string][]bool    // scripted IsAttached results by session
	AttachedErrors   map[string]error     // per-session IsAttachedWithError errors for testing
	PeekOutput       map[string]string    // session → canned peek output
	Activity         map[string]time.Time // session → last activity time
	// Bindings are the threads a [FullFake]'s SessionBinding reports, by
	// session name.
	Bindings map[string]SessionBinding
	// KeyedDeliveries are the deliveries a [FullFake] holds, by session name
	// then delivery key: the first keyed delivery under a key stays, and
	// LookupDelivery finds it. A test may seed it; it is created on first
	// use.
	KeyedDeliveries map[string]map[string]DeliveryReceipt
	// LookupDeliveryErrors fail a [FullFake]'s LookupDelivery by session
	// name.
	LookupDeliveryErrors   map[string]error
	StartErrors            map[string]error // per-session Start errors for testing
	StopErrors             map[string]error // per-session Stop errors for testing
	StopLeavesRunning      map[string]bool  // per-session Stop returns nil without deleting the session
	PendingInteractions    map[string]*PendingInteraction
	PendingErrors          map[string]error // per-session Pending errors for testing
	RespondErrors          map[string]error // per-session Respond errors for testing; the answer is recorded as a call, not applied
	Responses              map[string][]InteractionResponse
	SleepCapabilityValue   SessionSleepCapability
	TurnInterruptModeValue TurnInterruptMode // reported by TurnInterruptMode; empty reads as keystroke
	InputFencingValue      InputFencing      // reported by InputFencing; empty reads as atomic
	SteerModeValue         SteerMode         // reported by SteerMode; empty reads as keystroke
	WaitForIdleErrors      map[string]error
	WaitForIdleSequence    map[string][]error
	DialogErrors           map[string]error
	// MidSessionDialogErrors fail DismissMidSessionDialog per session name,
	// after the call is recorded.
	MidSessionDialogErrors  map[string]error
	ResetTurnErrors         map[string]error
	InterruptBoundaryErrors map[string]error
	// InterruptErrors fail Interrupt and InterruptFenced per session name,
	// after the call is recorded.
	InterruptErrors  map[string]error
	ClearInputErrors map[string]error
	// BackgroundWorkStopErrors configures Fake.StopBackgroundWork errors per
	// session name; an absent entry stops successfully.
	BackgroundWorkStopErrors map[string]error
	RemoveMetaErrors         map[string]map[string]error // per-session/key RemoveMeta errors for testing
	GetMetaErrors            map[string]map[string]error // per-session/key GetMeta errors for testing
	// WaitForIdleGates blocks WaitForIdle on a per-name channel until the
	// caller closes it. A nil or absent entry returns the configured
	// WaitForIdleErrors value immediately. The gate is read under f.mu
	// and the lock is released before the block, so other Fake methods
	// remain callable while a probe is gated.
	WaitForIdleGates map[string]chan struct{}
	// WaitForIdleStarted signals when WaitForIdle has recorded its call and is
	// about to consult configured results. Tests use this to coordinate
	// cancellation without relying on wall-clock sleeps.
	WaitForIdleStarted map[string]chan struct{}
	// ExecResults configures Fake.Exec output/code/err per session name; an
	// absent entry returns empty success.
	ExecResults map[string]FakeExecResult
	// RelaunchErrors configures Fake.Relaunch errors per session name; an absent
	// entry relaunches successfully (records the call, updates the live config).
	RelaunchErrors map[string]error
	// NudgeErrors configures Fake.Nudge/Fake.NudgeNow errors per session name;
	// an absent entry nudges successfully.
	NudgeErrors map[string]error
	// ListingUnattested makes Fake.ListRunningComplete report false, modeling
	// a provider whose ListRunning may omit live sessions.
	ListingUnattested bool
	// TurnScripts script a FullFake's TurnFenceProvider by session name. Every
	// turn read (ObserveTurn, InterruptTurn's fence read, each WaitTurnEnded
	// read) takes the next entry, and the last entry repeats; "" means no turn.
	// A session with no script has no turn in progress.
	TurnScripts map[string][]string
	// TurnReadErrors fail turn reads by session name, in order. A nil entry
	// reads the script.
	TurnReadErrors map[string][]error
	// InterruptTurnErrors fail InterruptTurn after a matching fence read.
	InterruptTurnErrors map[string]error
	// FencedTurnInterrupts makes InterruptTurn answer Fenced: true.
	FencedTurnInterrupts bool
	// TurnCapabilityScripts script a FullFake's TurnCapabilities by session
	// name. Each call takes the next entry, and the last entry repeats. A
	// session with no script reports nothing on every axis.
	TurnCapabilityScripts map[string][]TurnCapabilities
	// TurnHistoryScripts script a FullFake's TurnHistory by session name. Each
	// read takes the next entry, and the last entry repeats. A session with no
	// script has no current or recent turn.
	TurnHistoryScripts map[string][]TurnHistory
	// TurnHistoryErrors fail TurnHistory reads by session name, in order. A
	// nil entry reads the script.
	TurnHistoryErrors map[string][]error
	// ProgramPanes are the agent-pane rows a FullFake's ProgramStatus judges
	// with [JudgeProgramStatus], by session name; a running session without
	// one reads Unread, as under the switch off. HealProgramCapture rewrites
	// them. Use SetProgramPane and ProgramPane while other goroutines may
	// read the fake.
	ProgramPanes map[string]ProgramPaneRow
	// ProgramCachedPanes model a state cache whose snapshot lags the pane:
	// a FullFake's ProgramStatus judges a session's row here in place of
	// its ProgramPanes row, while every fresh read (ProgramStatusShadowRead,
	// ProgramStatusHoldRead) judges ProgramPanes. Absent, both agree.
	ProgramCachedPanes map[string]ProgramPaneRow
	// StartupNudgeHandbacks are the startup nudges a FullFake hands back
	// once per session name ([StartupNudgeHandbackProvider]), as a leaf
	// whose Start found its program blocked through the startup ladder.
	// Use SetStartupNudgeHandback while other goroutines may read the fake.
	StartupNudgeHandbacks map[string]StartupNudge
	// ProgramStatusErrors fail a FullFake's ProgramStatus by session name.
	ProgramStatusErrors map[string]error
	// ProgramCaptureHealErrors fail a FullFake's HealProgramCapture by
	// session name.
	ProgramCaptureHealErrors map[string]error
	// ProgramShadowSink is the comparison sink a FullFake hands out as a
	// shadowing leaf ([ProgramStatusShadowProvider]); nil, as under a switch
	// that is not shadow, records nothing.
	ProgramShadowSink ProgramStatusComparisonSink
	// programArms counts the captures HealProgramCapture armed, naming each
	// one's nonce.
	programArms int
	// ScreenTurnRunning makes a FullFake's screen show a turn in progress by
	// session name, as a pane whose busy indicator is drawn does: TurnRunning
	// answers true and SnapshotIdle false. An absent entry shows no turn.
	ScreenTurnRunning map[string]bool
	// ScreenReadErrors fail a FullFake's TurnRunning by session name, as a
	// screen that cannot be captured does.
	ScreenReadErrors map[string]error
	// HeldOpen are the files a FullFake's HeldFiles names by session name,
	// as the files a running session's process tree holds open.
	HeldOpen map[string][]string
	// HeldOpenErrors fail a FullFake's HeldFiles by session name, as a
	// process tree that cannot be read does.
	HeldOpenErrors map[string]error
	// PaneActivity is the activity a FullFake's FreshActivity reads by
	// session name, the session's own clock where it has moved past the
	// Activity that GetLastActivity serves, as a pane that drew after the
	// tmux fleet snapshot was taken has. An absent entry reads Activity.
	PaneActivity map[string]time.Time
	// PaneActivityErrors fail a FullFake's FreshActivity by session name.
	PaneActivityErrors map[string]error
}

var (
	_ ProcessTableScanner = (*Fake)(nil)
	_ RelaunchProvider    = (*Fake)(nil)
	_ ListingAttestation  = (*Fake)(nil)
	_ InputClearProvider  = (*Fake)(nil)
	_ FencedInputProvider = (*Fake)(nil)

	_ BackgroundWorkStopper     = (*Fake)(nil)
	_ FencedInteractionProvider = (*Fake)(nil)

	_ AttachmentObserverWithError = (*Fake)(nil)
	_ MidSessionDialogDismisser   = (*Fake)(nil)
)

// Call records a single method invocation on [Fake].
type Call struct {
	Method  string         // method name (e.g. "Start", "Stop", "SetMeta")
	Name    string         // session name argument
	Config  Config         // only set for Start calls
	Message string         // only set for Nudge/SendKeys calls (flattened text)
	Content []ContentBlock // only set for Nudge calls (structured content)
	// DeliveryKey is set for a Nudge delivered through
	// [KeyedNudgeProvider.NudgeKeyed] (a [FullFake]'s).
	DeliveryKey string
	// Key is set for meta calls, and for a [FullFake]'s turn-fence calls to
	// the turn they name (empty for ObserveTurn and TurnHistory).
	Key string
	// Value is set for SetMeta calls, and for a [FullFake]'s InterruptTurn to
	// what it did: sent, not_current or error.
	Value     string
	Src       string // only set for CopyTo calls
	Dst       string // only set for CopyTo calls
	RequestID string // only set for Respond calls
	Action    string // only set for Respond calls
	// Fence is set for a call made under an input fence: a fenced nudge,
	// keys or interrupt, a ctx-fenced ClearInput, DismissKnownDialogs or
	// ResetInterruptedTurn, and a refused one (Method "FenceMismatch").
	Fence InputFence
}

// FakeExecResult configures one [Fake.Exec] outcome.
type FakeExecResult struct {
	Output string
	Code   int
	Err    error
}

// CountCalls returns the number of recorded calls matching method and name.
func (f *Fake) CountCalls(method, name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, call := range f.Calls {
		if call.Method == method && call.Name == name {
			count++
		}
	}
	return count
}

// SnapshotCalls returns a copy of the recorded calls taken under lock. Range
// over this instead of the exported Calls field when other goroutines may
// still be invoking the fake; reading Calls directly while a concurrent
// method appends to it is a data race.
func (f *Fake) SnapshotCalls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Call, len(f.Calls))
	copy(out, f.Calls)
	return out
}

// NewFake returns a ready-to-use [Fake].
func NewFake() *Fake {
	return &Fake{
		sessions:                make(map[string]Config),
		meta:                    make(map[string]map[string]string),
		OrphanedRuntimes:        make(map[string]LiveRuntime),
		Zombies:                 make(map[string]bool),
		Attached:                make(map[string]bool),
		AttachedErrors:          make(map[string]error),
		AttachedSequence:        make(map[string][]bool),
		StartErrors:             make(map[string]error),
		StopErrors:              make(map[string]error),
		StopLeavesRunning:       make(map[string]bool),
		PendingInteractions:     make(map[string]*PendingInteraction),
		Responses:               make(map[string][]InteractionResponse),
		SleepCapabilityValue:    SessionSleepCapabilityFull,
		WaitForIdleErrors:       make(map[string]error),
		WaitForIdleSequence:     make(map[string][]error),
		DialogErrors:            make(map[string]error),
		MidSessionDialogErrors:  make(map[string]error),
		ResetTurnErrors:         make(map[string]error),
		InterruptBoundaryErrors: make(map[string]error),
		InterruptErrors:         make(map[string]error),
		ClearInputErrors:        make(map[string]error),
		RemoveMetaErrors:        make(map[string]map[string]error),
		GetMetaErrors:           make(map[string]map[string]error),
		PendingErrors:           make(map[string]error),
		RespondErrors:           make(map[string]error),
		WaitForIdleGates:        make(map[string]chan struct{}),
		WaitForIdleStarted:      make(map[string]chan struct{}),
		RelaunchErrors:          make(map[string]error),
	}
}

// NewFailFake returns a [Fake] where Start, Stop, and Attach always fail
// and IsRunning always returns false. Useful for testing error paths in
// session-dependent commands.
func NewFailFake() *Fake {
	return &Fake{
		sessions:                make(map[string]Config),
		meta:                    make(map[string]map[string]string),
		OrphanedRuntimes:        make(map[string]LiveRuntime),
		Zombies:                 make(map[string]bool),
		Attached:                make(map[string]bool),
		AttachedErrors:          make(map[string]error),
		StartErrors:             make(map[string]error),
		StopErrors:              make(map[string]error),
		StopLeavesRunning:       make(map[string]bool),
		PendingInteractions:     make(map[string]*PendingInteraction),
		Responses:               make(map[string][]InteractionResponse),
		SleepCapabilityValue:    SessionSleepCapabilityFull,
		WaitForIdleErrors:       make(map[string]error),
		WaitForIdleSequence:     make(map[string][]error),
		DialogErrors:            make(map[string]error),
		MidSessionDialogErrors:  make(map[string]error),
		ResetTurnErrors:         make(map[string]error),
		InterruptBoundaryErrors: make(map[string]error),
		InterruptErrors:         make(map[string]error),
		ClearInputErrors:        make(map[string]error),
		RemoveMetaErrors:        make(map[string]map[string]error),
		WaitForIdleGates:        make(map[string]chan struct{}),
		WaitForIdleStarted:      make(map[string]chan struct{}),
		RelaunchErrors:          make(map[string]error),
		broken:                  true,
	}
}

// Start creates a fake session. Returns an error if the name is taken.
// When broken, always returns an error.
func (f *Fake) Start(_ context.Context, name string, cfg Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Start", Name: name, Config: cfg})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.StartErrors[name]; ok {
		return err
	}
	if _, exists := f.sessions[name]; exists {
		return fmt.Errorf("%w: session %q", ErrSessionExists, name)
	}
	f.sessions[name] = cfg
	return nil
}

// Stop removes a fake session. Returns nil if it doesn't exist.
// When broken, always returns an error.
func (f *Fake) Stop(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Stop", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.StopErrors[name]; ok {
		return err
	}
	if f.StopLeavesRunning[name] {
		return nil
	}
	delete(f.sessions, name)
	return nil
}

// Relaunch records a warm-box agent relaunch and, on success, updates the live
// session config without a Stop+Start cycle (the box is reused). Returns
// ErrSessionNotFound when no session exists (no warm box to relaunch into), a
// configured RelaunchErrors entry, or — when broken — a generic error. Tests
// assert a Relaunch call (vs Stop+Start) to verify launch-only drift handling.
func (f *Fake) Relaunch(_ context.Context, name string, cfg Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Relaunch", Name: name, Config: cfg})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.RelaunchErrors[name]; ok && err != nil {
		return err
	}
	if _, exists := f.sessions[name]; !exists {
		return fmt.Errorf("%w: %q", ErrSessionNotFound, name)
	}
	f.sessions[name] = cfg
	return nil
}

// Interrupt records the call. Best-effort: returns nil normally,
// or an error if the fake is broken.
func (f *Fake) Interrupt(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Interrupt", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return f.InterruptErrors[name]
}

// DismissKnownDialogs records the call and returns the configured result.
// Under a ctx input fence it is refused, unrecorded, unless the fence matches
// (see checkFenceLocked).
func (f *Fake) DismissKnownDialogs(ctx context.Context, name string, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fence, err := f.ctxFenceLocked(ctx, name)
	if err != nil {
		return err
	}
	f.Calls = append(f.Calls, Call{Method: "DismissKnownDialogs", Name: name, Value: timeout.String(), Fence: fence})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.DialogErrors[name]; ok {
		return err
	}
	return nil
}

// DismissMidSessionDialog answers from the session's peek output, as tmux
// answers from the pane: with no dialog [MidSessionDialogShowing] reads there
// it reports none dismissed and records nothing. With one it applies a ctx
// input fence as DismissKnownDialogs does, records the call, and reports the
// dialog dismissed, clearing the output as the dialog closing would; a
// configured MidSessionDialogErrors entry fails the call instead.
func (f *Fake) DismissMidSessionDialog(ctx context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken {
		return false, fmt.Errorf("session unavailable")
	}
	if !MidSessionDialogShowing(f.PeekOutput[name]) {
		return false, nil
	}
	fence, err := f.ctxFenceLocked(ctx, name)
	if err != nil {
		return false, err
	}
	f.Calls = append(f.Calls, Call{Method: "DismissMidSessionDialog", Name: name, Fence: fence})
	if err, ok := f.MidSessionDialogErrors[name]; ok {
		return false, err
	}
	f.PeekOutput[name] = ""
	return true, nil
}

// ResetInterruptedTurn records the call and returns the configured result,
// honoring a ctx input fence as DismissKnownDialogs does.
func (f *Fake) ResetInterruptedTurn(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fence, err := f.ctxFenceLocked(ctx, name)
	if err != nil {
		return err
	}
	f.Calls = append(f.Calls, Call{Method: "ResetInterruptedTurn", Name: name, Fence: fence})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.ResetTurnErrors[name]; ok {
		return err
	}
	return nil
}

// WaitForInterruptBoundary records the call and returns the configured result.
func (f *Fake) WaitForInterruptBoundary(_ context.Context, name string, since time.Time, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{
		Method: "WaitForInterruptBoundary",
		Name:   name,
		Key:    since.UTC().Format(time.RFC3339Nano),
		Value:  timeout.String(),
	})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.InterruptBoundaryErrors[name]; ok {
		return err
	}
	return nil
}

// StopBackgroundWork records the call and returns the configured result.
func (f *Fake) StopBackgroundWork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "StopBackgroundWork", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.BackgroundWorkStopErrors[name]; ok {
		return err
	}
	return nil
}

// ClearInput records the call (the restore window in Value) and returns the
// configured result, honoring a ctx input fence as DismissKnownDialogs does.
func (f *Fake) ClearInput(ctx context.Context, name string, restoreWindow time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fence, err := f.ctxFenceLocked(ctx, name)
	if err != nil {
		return err
	}
	f.Calls = append(f.Calls, Call{Method: "ClearInput", Name: name, Value: restoreWindow.String(), Fence: fence})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.ClearInputErrors[name]; ok {
		return err
	}
	return nil
}

// IsRunning reports whether the fake session exists.
// When broken, always returns false.
func (f *Fake) IsRunning(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "IsRunning", Name: name})
	if f.broken {
		return false
	}
	_, exists := f.sessions[name]
	return exists
}

// SetAttached sets the canned attached state for the named session.
// Used in test setup.
func (f *Fake) SetAttached(name string, val bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Attached == nil {
		f.Attached = make(map[string]bool)
	}
	f.Attached[name] = val
}

// SetAttachedSequence scripts successive IsAttached results for a session.
func (f *Fake) SetAttachedSequence(name string, values ...bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.AttachedSequence == nil {
		f.AttachedSequence = make(map[string][]bool)
	}
	f.AttachedSequence[name] = append([]bool(nil), values...)
}

// IsAttached reports whether the fake session has an attached terminal.
// When broken, always returns false.
func (f *Fake) IsAttached(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "IsAttached", Name: name})
	return f.attachedLocked(name)
}

// IsAttachedWithError returns the configured AttachedErrors entry for the
// named session. Without one it answers exactly as [Fake.IsAttached] with a
// nil error, so tests that never set an error see no difference.
func (f *Fake) IsAttachedWithError(name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "IsAttachedWithError", Name: name})
	if err := f.AttachedErrors[name]; err != nil {
		return false, err
	}
	return f.attachedLocked(name), nil
}

// attachedLocked is the shared IsAttached answer. The caller holds f.mu.
func (f *Fake) attachedLocked(name string) bool {
	if f.broken {
		return false
	}
	if seq := f.AttachedSequence[name]; len(seq) > 0 {
		next := seq[0]
		if len(seq) == 1 {
			delete(f.AttachedSequence, name)
		} else {
			f.AttachedSequence[name] = seq[1:]
		}
		return next
	}
	return f.Attached[name]
}

// Attach records the call but returns immediately (no terminal to attach).
// When broken, always returns an error.
func (f *Fake) Attach(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Attach", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if _, exists := f.sessions[name]; !exists {
		return fmt.Errorf("%w: %q", ErrSessionNotFound, name)
	}
	return nil
}

// ProcessAlive reports whether the named session has a live agent process.
// Returns true if processNames is empty (no check possible).
// Returns false if the session does not exist, is in the Zombies set, or
// the fake is broken.
func (f *Fake) ProcessAlive(name string, processNames []string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "ProcessAlive", Name: name})
	if f.broken {
		return false
	}
	if len(processNames) == 0 {
		return true
	}
	if _, exists := f.sessions[name]; !exists {
		return false
	}
	return !f.Zombies[name]
}

// Nudge records the call and returns nil (or an error if broken).
func (f *Fake) Nudge(name string, content []ContentBlock) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{
		Method:  "Nudge",
		Name:    name,
		Message: FlattenText(content),
		Content: content,
	})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.NudgeErrors[name]; ok {
		return err
	}
	return nil
}

// NudgeNow records the call and returns nil (or an error if broken).
func (f *Fake) NudgeNow(name string, content []ContentBlock) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{
		Method:  "NudgeNow",
		Name:    name,
		Message: FlattenText(content),
		Content: content,
	})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.NudgeErrors[name]; ok {
		return err
	}
	return nil
}

// SetPendingInteraction configures a structured pending interaction for the
// named session. A nil value clears any pending interaction.
func (f *Fake) SetPendingInteraction(name string, pending *PendingInteraction) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.PendingInteractions == nil {
		f.PendingInteractions = make(map[string]*PendingInteraction)
	}
	if pending == nil {
		delete(f.PendingInteractions, name)
		return
	}
	copyPending := *pending
	f.PendingInteractions[name] = &copyPending
}

// Pending returns the configured pending interaction for the named session.
func (f *Fake) Pending(name string) (*PendingInteraction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Pending", Name: name})
	if f.broken {
		return nil, fmt.Errorf("session unavailable")
	}
	if err := f.PendingErrors[name]; err != nil {
		return nil, err
	}
	pending := f.PendingInteractions[name]
	if pending == nil {
		return nil, nil
	}
	copyPending := *pending
	return &copyPending, nil
}

// Respond records the response and clears the matching pending interaction.
func (f *Fake) Respond(name string, response InteractionResponse) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.respondLocked(name, response, InputFence{})
}

// ResponseFencing returns the configured input fencing, atomic when unset:
// the fake fences answers as it fences input.
func (f *Fake) ResponseFencing(string) InputFencing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inputFencingLocked()
}

// RespondFenced implements [FencedInteractionProvider]: when fence matches
// it answers as [Fake.Respond] does, recording the fence on the call;
// otherwise see checkFenceLocked.
func (f *Fake) RespondFenced(_ context.Context, name string, fence InputFence, response InteractionResponse) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkFenceLocked(name, fence); err != nil {
		return err
	}
	return f.respondLocked(name, response, fence)
}

// respondLocked records one answer, under fence when it is set, and clears
// the matching pending interaction. The caller holds f.mu.
func (f *Fake) respondLocked(name string, response InteractionResponse, fence InputFence) error {
	f.Calls = append(f.Calls, Call{
		Method:    "Respond",
		Name:      name,
		RequestID: response.RequestID,
		Action:    response.Action,
		Message:   response.Text,
		Fence:     fence,
	})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err := f.RespondErrors[name]; err != nil {
		return err
	}
	pending := f.PendingInteractions[name]
	if pending == nil {
		return fmt.Errorf("no pending interaction: %w", ErrInteractionGone)
	}
	if pending.RequestID != "" && response.RequestID != "" && pending.RequestID != response.RequestID {
		return fmt.Errorf("pending interaction %q does not match request %q: %w", pending.RequestID, response.RequestID, ErrInteractionGone)
	}
	if response.RequestID == "" {
		response.RequestID = pending.RequestID
	}
	if f.Responses == nil {
		f.Responses = make(map[string][]InteractionResponse)
	}
	f.Responses[name] = append(f.Responses[name], response)
	delete(f.PendingInteractions, name)
	return nil
}

// SetMeta stores a key-value pair for the named session.
func (f *Fake) SetMeta(name, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "SetMeta", Name: name, Key: key, Value: value})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if f.meta[name] == nil {
		f.meta[name] = make(map[string]string)
	}
	f.meta[name][key] = value
	return nil
}

// GetMeta retrieves a metadata value. Returns ("", nil) if not set.
func (f *Fake) GetMeta(name, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "GetMeta", Name: name, Key: key})
	if f.broken {
		return "", fmt.Errorf("session unavailable")
	}
	if err := f.GetMetaErrors[name][key]; err != nil {
		return "", err
	}
	return f.meta[name][key], nil
}

// RemoveMeta removes a metadata key from the named session.
func (f *Fake) RemoveMeta(name, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "RemoveMeta", Name: name, Key: key})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if keyed := f.RemoveMetaErrors[name]; keyed != nil {
		if err := keyed[key]; err != nil {
			return err
		}
	}
	delete(f.meta[name], key)
	return nil
}

// SetPeekOutput sets the canned output returned by [Fake.Peek] for the
// named session. Used in test setup.
func (f *Fake) SetPeekOutput(name, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.PeekOutput == nil {
		f.PeekOutput = make(map[string]string)
	}
	f.PeekOutput[name] = content
}

// Peek returns canned output for the named session. Records the call.
// Returns ("", error) if broken.
func (f *Fake) Peek(name string, _ int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Peek", Name: name})
	if f.broken {
		return "", fmt.Errorf("session unavailable")
	}
	return f.PeekOutput[name], nil
}

// ListRunning returns session names matching the given prefix.
func (f *Fake) ListRunning(prefix string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "ListRunning"})
	if f.broken {
		return nil, fmt.Errorf("session unavailable")
	}
	var names []string
	for name := range f.sessions {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names, nil
}

// ListRunningComplete implements [ListingAttestation]: the in-memory listing
// is complete unless ListingUnattested is set.
func (f *Fake) ListRunningComplete() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.ListingUnattested
}

// Synthetic pids for the Fake's provider-owned pane root. The parent is a
// stand-in for the provider's server process: what matters to consumers is that
// it is > 1, i.e. the root has NOT been reparented to init.
const (
	fakePaneRootPID       = 4242
	fakeProviderServerPID = 4200
)

// FindRuntimesBySessionID returns fake tracked and orphaned runtimes matching
// a GC_SESSION_ID. Empty id returns all runtimes with a session ID.
func (f *Fake) FindRuntimesBySessionID(id string) ([]LiveRuntime, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "FindRuntimesBySessionID", Name: id})
	if f.broken {
		return nil, fmt.Errorf("finding runtimes for session %q: session unavailable", id)
	}

	var out []LiveRuntime
	for sid, runtime := range f.OrphanedRuntimes {
		sessionID := runtime.SessionID
		if sessionID == "" {
			sessionID = sid
		}
		if sessionID == "" {
			continue
		}
		if id != "" && sessionID != id {
			continue
		}
		runtime.SessionID = sessionID
		runtime.IsTracked = false
		out = append(out, runtime)
	}
	for _, extra := range f.ExtraRuntimes {
		if id != "" && strings.TrimSpace(extra.SessionID) != id {
			continue
		}
		out = append(out, extra)
	}
	for name, cfg := range f.sessions {
		sessionID := cfg.Env["GC_SESSION_ID"]
		if sessionID == "" {
			continue
		}
		if id != "" && sessionID != id {
			continue
		}
		city := cfg.Env["GC_CITY_PATH"]
		if city == "" {
			city = cfg.Env["GC_CITY"]
		}
		// A live provider-owned pane: its root process still has the provider's
		// server as its parent, so PPID is a real pid rather than init and the
		// scan can positively attribute the parent to the provider. That
		// attribution is what separates this pane from a process that merely
		// inherited GC_SESSION_ID (modeled through ExtraRuntimes, which sets no
		// fields of its own), so it must be part of the fixture.
		out = append(out, LiveRuntime{
			SessionID:                      sessionID,
			City:                           city,
			ProviderName:                   name,
			IsTracked:                      true,
			PID:                            fakePaneRootPID,
			PPID:                           fakeProviderServerPID,
			ParentIsProviderInfrastructure: true,
			Name:                           cfg.Env["GC_AGENT_PROCESS"],
		})
	}
	return out, nil
}

// TerminateRuntime records a process-table termination and removes the fake
// orphan entry for the runtime's session ID. Missing entries are already gone.
func (f *Fake) TerminateRuntime(runtime LiveRuntime) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Value carries the PID: a session can have several scan hits (its pane root
	// plus any detached process that merely inherited GC_SESSION_ID), so tests
	// asserting WHICH process was terminated need more than the session id.
	f.Calls = append(f.Calls, Call{Method: "TerminateRuntime", Name: runtime.SessionID, Value: strconv.Itoa(runtime.PID)})
	if f.broken {
		return fmt.Errorf("terminating runtime %q: session unavailable", runtime.SessionID)
	}
	delete(f.OrphanedRuntimes, runtime.SessionID)
	return nil
}

// SetActivity sets the canned last activity time for the named session.
// Used in test setup.
func (f *Fake) SetActivity(name string, t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Activity == nil {
		f.Activity = make(map[string]time.Time)
	}
	f.Activity[name] = t
}

// GetLastActivity returns the configured activity time for the named session.
// Returns zero time if not set.
func (f *Fake) GetLastActivity(name string) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "GetLastActivity", Name: name})
	if f.broken {
		return time.Time{}, fmt.Errorf("session unavailable")
	}
	return f.Activity[name], nil
}

// ClearScrollback records the call and returns nil (or error if broken).
func (f *Fake) ClearScrollback(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "ClearScrollback", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return nil
}

// WaitForIdle records the call and returns the configured result. When
// WaitForIdleGates[name] is set, the method releases f.mu and blocks on
// the gate (or ctx cancellation) before returning, giving tests
// deterministic control over when the call completes.
func (f *Fake) WaitForIdle(ctx context.Context, name string, _ time.Duration) error {
	f.mu.Lock()
	f.Calls = append(f.Calls, Call{Method: "WaitForIdle", Name: name})
	if started := f.WaitForIdleStarted[name]; started != nil {
		close(started)
		delete(f.WaitForIdleStarted, name)
	}
	if f.broken {
		f.mu.Unlock()
		return fmt.Errorf("session unavailable")
	}
	if seq := f.WaitForIdleSequence[name]; len(seq) > 0 {
		err := seq[0]
		f.WaitForIdleSequence[name] = append([]error(nil), seq[1:]...)
		f.mu.Unlock()
		return err
	}
	err, ok := f.WaitForIdleErrors[name]
	if !ok {
		f.mu.Unlock()
		return ErrInteractionUnsupported
	}
	gate := f.WaitForIdleGates[name]
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

// CopyTo records the call and returns nil (or error if broken).
func (f *Fake) CopyTo(name, src, relDst string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "CopyTo", Name: name, Src: src, Dst: relDst})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return nil
}

// SendKeys records the call and returns nil (or error if broken).
func (f *Fake) SendKeys(name string, keys ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "SendKeys", Name: name, Message: strings.Join(keys, " ")})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return nil
}

// Fake implements the optional connection primitive.
var _ ExecProvider = (*Fake)(nil)

// Exec records the call and returns the configured result for name, or empty
// success. Implements [ExecProvider]. Tests that need a specific output/exit
// code set ExecResults[name]; a broken fake returns a transport error.
func (f *Fake) Exec(_ context.Context, name string, argv []string) ([]byte, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "Exec", Name: name, Message: strings.Join(argv, " ")})
	if f.broken {
		return nil, -1, fmt.Errorf("session unavailable")
	}
	if res, ok := f.ExecResults[name]; ok {
		return []byte(res.Output), res.Code, res.Err
	}
	return nil, 0, nil
}

// Capabilities returns the fake provider's capabilities.
// By default, reports both attachment and activity as available.
func (f *Fake) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{
		CanReportAttachment: true,
		CanReportActivity:   true,
	}
}

// SleepCapability returns the configured idle sleep capability.
func (f *Fake) SleepCapability(string) SessionSleepCapability {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SleepCapabilityValue == "" {
		return SessionSleepCapabilityFull
	}
	return f.SleepCapabilityValue
}

// TurnInterruptMode returns the configured turn-interrupt mode. It records no
// call: like SleepCapability it reports a fixed trait of the runtime.
func (f *Fake) TurnInterruptMode(string) TurnInterruptMode {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.TurnInterruptModeValue
}

// SteerMode returns the configured steer mode, keystroke when unset: the
// fake types NudgeNow as tmux does. It records no call: like
// TurnInterruptMode it reports a fixed trait of the runtime.
func (f *Fake) SteerMode(string) SteerMode {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SteerModeValue == "" {
		return SteerKeystroke
	}
	return f.SteerModeValue
}

// LastStartConfig returns the Config used in the most recent Start call for
// the named session, or nil if no Start was recorded for that name.
func (f *Fake) LastStartConfig(name string) *Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.Calls) - 1; i >= 0; i-- {
		if f.Calls[i].Method == "Start" && f.Calls[i].Name == name {
			cfg := f.Calls[i].Config
			return &cfg
		}
	}
	return nil
}

// LastRelaunchConfig returns the Config used in the most recent Relaunch call
// for the named session, or nil if no Relaunch was recorded for that name.
func (f *Fake) LastRelaunchConfig(name string) *Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.Calls) - 1; i >= 0; i-- {
		if f.Calls[i].Method == "Relaunch" && f.Calls[i].Name == name {
			cfg := f.Calls[i].Config
			return &cfg
		}
	}
	return nil
}

// RunLive records the call and returns nil (or error if broken).
func (f *Fake) RunLive(name string, _ Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: "RunLive", Name: name})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return nil
}

// InputFencing returns the configured input fencing, atomic when unset. It
// records no call: like TurnInterruptMode it reports a fixed trait.
func (f *Fake) InputFencing(string) InputFencing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inputFencingLocked()
}

func (f *Fake) inputFencingLocked() InputFencing {
	if f.InputFencingValue == "" {
		return InputFencingAtomic
	}
	return f.InputFencingValue
}

// checkFenceLocked compares fence with the incarnation name's start
// environment names (InputFenceFromEnv of its Config.Env). A fence that names
// no incarnation is ErrInvalidInputFence; a fake configured as
// InputFencingNone refuses with ErrInputFenceUnsupported. A miss (no session,
// a zombie, an env with no token, another incarnation) records a
// "FenceMismatch" call and returns a *FenceMismatchError. The caller holds
// f.mu.
func (f *Fake) checkFenceLocked(name string, fence InputFence) error {
	if err := fence.Validate(); err != nil {
		return err
	}
	if f.inputFencingLocked() == InputFencingNone {
		return fmt.Errorf("session %q: %w", name, ErrInputFenceUnsupported)
	}
	found := FenceFoundAbsent
	if cfg, ok := f.sessions[name]; ok {
		live, proven := InputFenceFromEnv(cfg.Env)
		switch {
		case f.Zombies[name]:
			found = FenceFoundDead
		case !proven:
			found = FenceFoundUnproven
		case live == fence:
			return nil
		default:
			found = live.Digest()
		}
	}
	f.Calls = append(f.Calls, Call{Method: "FenceMismatch", Name: name, Fence: fence})
	return &FenceMismatchError{Session: name, Found: found}
}

// ctxFenceLocked applies the input fence ctx carries; a fake configured as
// InputFencingNone refuses it with ErrInputFenceUnsupported rather than run
// unfenced. It returns the fence applied, zero when none. The caller holds
// f.mu.
func (f *Fake) ctxFenceLocked(ctx context.Context, name string) (InputFence, error) {
	fence, ok := InputFenceFrom(ctx)
	if !ok {
		return InputFence{}, nil
	}
	return fence, f.checkFenceLocked(name, fence)
}

// NudgeFenced implements [FencedInputProvider]: when n.Fence matches it
// records a Nudge (NudgeNow when n.Immediate) carrying the fence and the
// delivery key, and answers as [Fake.Nudge] does; otherwise see
// checkFenceLocked.
func (f *Fake) NudgeFenced(_ context.Context, name string, content []ContentBlock, n FencedNudge) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkFenceLocked(name, n.Fence); err != nil {
		return err
	}
	method := "Nudge"
	if n.Immediate {
		method = "NudgeNow"
	}
	f.Calls = append(f.Calls, Call{
		Method:      method,
		Name:        name,
		Message:     FlattenText(content),
		Content:     content,
		DeliveryKey: n.DeliveryKey,
		Fence:       n.Fence,
	})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	if err, ok := f.NudgeErrors[name]; ok {
		return err
	}
	return nil
}

// SendKeysFenced implements [FencedInputProvider]: SendKeys under fence.
func (f *Fake) SendKeysFenced(_ context.Context, name string, fence InputFence, keys ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkFenceLocked(name, fence); err != nil {
		return err
	}
	f.Calls = append(f.Calls, Call{Method: "SendKeys", Name: name, Message: strings.Join(keys, " "), Fence: fence})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return nil
}

// InterruptFenced implements [FencedInputProvider]: Interrupt under fence.
func (f *Fake) InterruptFenced(_ context.Context, name string, fence InputFence) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkFenceLocked(name, fence); err != nil {
		return err
	}
	f.Calls = append(f.Calls, Call{Method: "Interrupt", Name: name, Fence: fence})
	if f.broken {
		return fmt.Errorf("session unavailable")
	}
	return f.InterruptErrors[name]
}
