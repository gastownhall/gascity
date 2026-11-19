package main

import (
	"context"
	"errors"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// A fresh-mode cycle's turn boundary (ga-3795tj): before a live wake_mode=fresh
// session is killed and restarted onto a reassigned bead, its routed leaf is
// read for a boundary the kill would not cut through. Both reconcilers read
// it with readFreshCycleBoundary and decide on it with freshCycleHold; a
// hold defers the cycle, and no hold cycles it.

// freshBoundaryConfirmGap is the pause between the two pane looks: a pane
// that reads idle on both is at a prompt, not between two tool calls.
const freshBoundaryConfirmGap = 200 * time.Millisecond

// The holds a fresh cycle's boundary read can give, for logs and traces.
const (
	freshHoldTurnRunning        = "turn-running"
	freshHoldPendingInteraction = "pending-interaction"
	freshHoldBackgroundWork     = "background-work"
	freshHoldUnreadable         = "unreadable"
	freshHoldNoIdlePrompt       = "no-idle-prompt"
)

// freshBoundarySource is how the routed leaf reports a session's turn.
type freshBoundarySource uint8

const (
	// freshBoundaryUnobservable: the leaf takes neither a pane snapshot nor a
	// protocol turn read, so nothing can hold the cycle.
	freshBoundaryUnobservable freshBoundarySource = iota
	// freshBoundarySnapshot: pane looks (runtime.IdleSnapshotProvider).
	freshBoundarySnapshot
	// freshBoundaryTurn: the turn in progress, read by protocol
	// (runtime.TurnFenceProvider), on a leaf with no pane snapshot.
	freshBoundaryTurn
)

// freshTurnRead is what a protocol turn read said.
type freshTurnRead uint8

const (
	// freshTurnNone: no turn in progress, or no session to run one.
	freshTurnNone freshTurnRead = iota
	// freshTurnActive: a turn is in progress.
	freshTurnActive
	// freshTurnUnreadable: the runtime could not tell, or did not answer
	// within the bound.
	freshTurnUnreadable
)

// freshPaneLook is one pane snapshot: its classification, and whether it
// saw a menu awaiting a choice (runtime.ErrIdlePendingChoice).
type freshPaneLook struct {
	State         contentState
	PendingChoice bool
}

// freshBackgroundWork is what a boundary read's background-work report
// (runtime.BackgroundWorkObserver) said.
type freshBackgroundWork uint8

const (
	// freshBackgroundNone: no work reported, or the leaf (or its session's
	// provider) reports none, or the report was not read.
	freshBackgroundNone freshBackgroundWork = iota
	// freshBackgroundRunning: the provider reports work running in the
	// background of its prompt.
	freshBackgroundRunning
	// freshBackgroundUnreadable: the report could not be read, was not on
	// screen, or did not answer within the bound.
	freshBackgroundUnreadable
)

// freshBoundaryReading is one boundary read of a session on its routed leaf.
type freshBoundaryReading struct {
	Source freshBoundarySource
	// First and Second are the pane looks; Second is taken only after a
	// First that read idle, and stays contentUnread otherwise.
	First, Second freshPaneLook
	// Pending is the leaf's pending interaction, read beside the first look.
	Pending pendingInteractionAnswer
	// Background is the leaf's background-work report, read after a First
	// that read idle.
	Background freshBackgroundWork
	// Turn is the protocol turn read of a freshBoundaryTurn source.
	Turn freshTurnRead
}

// readFreshCycleBoundary reads name's boundary on leaf, each read bounded
// within ctx: a pane snapshot and its pending interaction, then, when that
// look reads idle, the background work its provider reports and a second
// look after freshBoundaryConfirmGap. A leaf with no pane snapshot is read
// for its turn by protocol, and one with neither is unobservable.
func readFreshCycleBoundary(ctx context.Context, leaf runtime.Provider, name string) freshBoundaryReading {
	snap, ok := leaf.(runtime.IdleSnapshotProvider)
	if !ok {
		if tf, ok := leaf.(runtime.TurnFenceProvider); ok {
			return freshBoundaryReading{Source: freshBoundaryTurn, Turn: boundedTurn(ctx, tf, name)}
		}
		return freshBoundaryReading{Source: freshBoundaryUnobservable}
	}
	r := freshBoundaryReading{Source: freshBoundarySnapshot, First: boundedPaneLook(ctx, snap, name)}
	if _, ok := leaf.(runtime.InteractionProvider); ok {
		r.Pending = boundedPending(ctx, leaf, name)
	}
	if r.First.State != contentIdle {
		return r
	}
	if obs, ok := leaf.(runtime.BackgroundWorkObserver); ok {
		r.Background = boundedBackgroundWork(ctx, obs, name)
	}
	t := time.NewTimer(freshBoundaryConfirmGap)
	defer t.Stop()
	select {
	case <-t.C:
		r.Second = boundedPaneLook(ctx, snap, name)
	case <-ctx.Done():
	}
	return r
}

// boundedPaneLook is one pane snapshot within ctx; a look past the bound
// stays contentUnread.
func boundedPaneLook(ctx context.Context, snap runtime.IdleSnapshotProvider, name string) freshPaneLook {
	look, ok := boundedProbe(ctx, func() freshPaneLook {
		look := freshPaneLook{State: contentError}
		defer func() { _ = recover() }()
		idle, err := snap.SnapshotIdle(name)
		switch {
		case errors.Is(err, runtime.ErrIdlePendingChoice):
			return freshPaneLook{State: contentIndeterminate, PendingChoice: true}
		case errors.Is(err, runtime.ErrIdleIndeterminate):
			return freshPaneLook{State: contentIndeterminate}
		case err != nil:
			return look
		case idle:
			return freshPaneLook{State: contentIdle}
		}
		return freshPaneLook{State: contentBusy}
	})
	if !ok {
		return freshPaneLook{State: contentUnread}
	}
	return look
}

// boundedTurn is tf's turn read of name within ctx. A runtime whose backend
// takes no turn reads (runtime.ErrInteractionUnsupported) or that hosts no
// such session reads no turn; a read past the bound is unreadable.
func boundedTurn(ctx context.Context, tf runtime.TurnFenceProvider, name string) freshTurnRead {
	turn, ok := boundedProbeCtx(ctx, func(ctx context.Context) freshTurnRead {
		st, err := tf.ObserveTurn(ctx, name)
		switch {
		case errors.Is(err, runtime.ErrInteractionUnsupported), errors.Is(err, runtime.ErrSessionNotFound):
			return freshTurnNone
		case err != nil:
			return freshTurnUnreadable
		case st.Active():
			return freshTurnActive
		}
		return freshTurnNone
	})
	if !ok {
		return freshTurnUnreadable
	}
	return turn
}

// boundedBackgroundWork is obs's background-work report on name within ctx;
// a report past the bound is unreadable.
func boundedBackgroundWork(ctx context.Context, obs runtime.BackgroundWorkObserver, name string) freshBackgroundWork {
	work, ok := boundedProbe(ctx, func() freshBackgroundWork {
		running, err := obs.BackgroundWorkRunning(name)
		switch {
		case errors.Is(err, runtime.ErrInteractionUnsupported):
			return freshBackgroundNone
		case err != nil:
			return freshBackgroundUnreadable
		case running:
			return freshBackgroundRunning
		}
		return freshBackgroundNone
	})
	if !ok {
		return freshBackgroundUnreadable
	}
	return work
}

// freshCycleHold is the hold r gives a fresh cycle, or "" when it may run.
// promptDeclared is whether the session's provider declares a ready prompt
// (ready_prompt_prefix), so a pane showing none is not at its prompt. A
// reading that cannot prove a boundary holds; a leaf that reports no
// boundary at all, or a pane with no declared prompt to find, does not.
func freshCycleHold(r freshBoundaryReading, promptDeclared bool) string {
	switch r.Source {
	case freshBoundaryUnobservable:
		return ""
	case freshBoundaryTurn:
		switch r.Turn {
		case freshTurnActive:
			return freshHoldTurnRunning
		case freshTurnUnreadable:
			return freshHoldUnreadable
		}
		return ""
	}
	looks := []freshPaneLook{r.First}
	if r.First.State == contentIdle {
		looks = append(looks, r.Second)
	}
	for _, l := range looks {
		if l.State == contentBusy {
			return freshHoldTurnRunning
		}
	}
	for _, l := range looks {
		if l.PendingChoice {
			return freshHoldPendingInteraction
		}
	}
	if r.Pending == pendingInteractionYes {
		return freshHoldPendingInteraction
	}
	if r.Background == freshBackgroundRunning {
		return freshHoldBackgroundWork
	}
	indeterminate := false
	for _, l := range looks {
		switch l.State {
		case contentUnread, contentError:
			return freshHoldUnreadable
		case contentIndeterminate:
			indeterminate = true
		}
	}
	if r.Pending == pendingInteractionUnknown || r.Background == freshBackgroundUnreadable {
		return freshHoldUnreadable
	}
	if indeterminate && promptDeclared {
		return freshHoldNoIdlePrompt
	}
	return ""
}

// freshPromptDeclared is whether tp's provider declares a ready prompt.
func freshPromptDeclared(tp TemplateParams) bool {
	return tp.Hints.ReadyPromptPrefix != ""
}
