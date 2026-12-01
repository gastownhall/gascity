package readywork

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/convoy"
)

// InputHoldReason names why InputAdmission withholds a row.
type InputHoldReason string

// The reasons an input member withholds its workflow's steps.
const (
	// InputHoldDispatch: a member carries a canonical dispatch-hold label
	// (beadmeta.HasDispatchHold).
	InputHoldDispatch InputHoldReason = "dispatch_hold"
	// InputHoldDeferred: a member is deferred (a deferred status, a future
	// defer_until, or a store-recorded deferral; beads.IsDeferred).
	InputHoldDeferred InputHoldReason = "deferred"
	// InputHoldBlocked: the store records a member's status as blocked.
	InputHoldBlocked InputHoldReason = "blocked"
)

// InputVerdict is InputAdmission's judgment of one row. The zero value admits.
type InputVerdict struct {
	// Withheld reports that the row may not start new execution now.
	Withheld bool
	// Reason says why a withheld row is withheld.
	Reason InputHoldReason
	// RootID is the row's workflow root, when it has one.
	RootID string
	// ConvoyID is the root's input convoy, when the chain reached it.
	ConvoyID string
	// MemberID is the input member that holds the row.
	MemberID string
	// BlockerID is the unreleased prerequisite of MemberID, for a
	// prerequisite hold.
	BlockerID string
}

// String renders a withheld verdict for a log line.
func (v InputVerdict) String() string {
	if !v.Withheld {
		return "admitted"
	}
	s := fmt.Sprintf("withheld (%s): workflow %s input convoy %s", v.Reason, v.RootID, v.ConvoyID)
	if v.MemberID != "" {
		s += " member " + v.MemberID
	}
	if v.BlockerID != "" {
		s += " blocked by " + v.BlockerID
	}
	return s
}

// InputAdmission judges whether a row may start NEW execution under its
// workflow's current input relations: the root's gc.input_convoy_id names a
// convoy whose tracked members are the workflow's input, and a step is
// withheld while one of them is held. It is read-only, reads every relation
// live across its legs, and memoizes each root's judgment for its own
// lifetime, which is one read, one demand pass or one hook invocation. It is
// safe for concurrent use.
type InputAdmission struct {
	legs []Leg
	now  func() time.Time

	mu    sync.Mutex
	roots map[string]rootAdmission
}

// rootAdmission is one root's memoized judgment.
type rootAdmission struct {
	verdict InputVerdict
	err     error
}

// NewInputAdmission returns an admission judging rows across legs, the same
// legs a ready read federates: the workflow's root is read from whichever leg
// holds it, as are its input convoy and members. now is the clock deferrals
// are judged against.
func NewInputAdmission(legs []Leg, now func() time.Time) *InputAdmission {
	if now == nil {
		now = time.Now
	}
	return &InputAdmission{legs: legs, now: now, roots: make(map[string]rootAdmission)}
}

// WorkflowRootID is the workflow root a row's input is judged by: its
// gc.root_bead_id when that names another bead, else the row itself when it
// carries gc.input_convoy_id. A step's root decides even when the formula's
// step metadata also stamps the input convoy id on the step: the root holds
// the workflow's contract. It returns "" for a row that is not part of a
// workflow (no root, or its own root without an input convoy).
func WorkflowRootID(row beads.Bead) string {
	if rootID := strings.TrimSpace(row.Metadata[beadmeta.RootBeadIDMetadataKey]); rootID != "" && rootID != row.ID {
		return rootID
	}
	if strings.TrimSpace(row.Metadata[beadmeta.InputConvoyIDMetadataKey]) != "" {
		return row.ID
	}
	return ""
}

// Judge judges row. Only an open row of a workflow is judged; every other row
// is admitted without a read. A read failure is returned, never folded into a
// verdict: the caller's own error policy decides what it means.
func (a *InputAdmission) Judge(ctx context.Context, row beads.Bead) (InputVerdict, error) {
	if a == nil || row.Status != "open" {
		return InputVerdict{}, nil
	}
	rootID := WorkflowRootID(row)
	if rootID == "" {
		return InputVerdict{}, nil
	}
	return a.judgeRoot(ctx, rootID, row)
}

// judgeRoot judges the input of workflow rootID, memoized per root. row is
// the row being judged, which is the root itself when rootID is its id.
func (a *InputAdmission) judgeRoot(ctx context.Context, rootID string, row beads.Bead) (InputVerdict, error) {
	a.mu.Lock()
	memo, ok := a.roots[rootID]
	a.mu.Unlock()
	if ok {
		return memo.verdict, memo.err
	}
	verdict, err := a.readRoot(ctx, rootID, row)
	if err != nil {
		verdict = InputVerdict{RootID: rootID}
	}
	if ctx.Err() == nil {
		a.mu.Lock()
		a.roots[rootID] = rootAdmission{verdict: verdict, err: err}
		a.mu.Unlock()
	}
	return verdict, err
}

// readRoot reads the chain root -> input convoy -> members and judges the
// members.
func (a *InputAdmission) readRoot(ctx context.Context, rootID string, row beads.Bead) (InputVerdict, error) {
	admit := InputVerdict{RootID: rootID}
	root := row
	if rootID != row.ID {
		held, err := a.locate(ctx, rootID)
		if err != nil {
			return admit, fmt.Errorf("reading workflow root %s: %w", rootID, err)
		}
		root = held.bead
	}
	convoyID := strings.TrimSpace(root.Metadata[beadmeta.InputConvoyIDMetadataKey])
	if convoyID == "" {
		return admit, nil
	}
	admit.ConvoyID = convoyID
	owner, err := a.locate(ctx, convoyID)
	if err != nil {
		return admit, fmt.Errorf("reading input convoy %s of workflow %s: %w", convoyID, rootID, err)
	}
	members, err := convoy.MembersThrough(beads.LiveFor(a.legs[owner.leg].Store), convoyID, true, func(id string) (beads.Bead, error) {
		held, err := a.locate(ctx, id)
		return held.bead, err
	})
	if err != nil {
		return admit, fmt.Errorf("reading input of workflow %s: %w", rootID, err)
	}
	for _, m := range members {
		if convoy.IsTerminalStatus(m.Status) {
			continue
		}
		if reason := memberHold(m, a.now()); reason != "" {
			v := admit
			v.Withheld, v.Reason, v.MemberID = true, reason, m.ID
			return v, nil
		}
	}
	return admit, nil
}

// memberHold is the hold a non-closed input member places on its own, from
// its row alone at now, or "" when it places none.
func memberHold(m beads.Bead, now time.Time) InputHoldReason {
	switch {
	case beadmeta.HasDispatchHold(m.Labels):
		return InputHoldDispatch
	case m.Status == "deferred", m.SourceStatus == "deferred", beads.IsDeferred(m, now):
		return InputHoldDeferred
	case m.SourceStatus == "blocked":
		return InputHoldBlocked
	}
	return ""
}

// locate reads id from every leg and returns the copy that holds it.
func (a *InputAdmission) locate(ctx context.Context, id string) (heldCopy, error) {
	copies, err := readCopies(ctx, a.legs, []string{id})
	if err != nil {
		return heldCopy{}, err
	}
	held := copies[id]
	if len(held) == 0 {
		return heldCopy{}, fmt.Errorf("bead %s: %w", id, beads.ErrNotFound)
	}
	return held[0], nil
}
