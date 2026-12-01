package readywork

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/molecule"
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
	// InputHoldPrerequisite: a member has a ready-blocking dependency whose
	// target, judged from every copy the legs hold, is not released.
	InputHoldPrerequisite InputHoldReason = "prerequisite"
	// InputHoldAmbiguous: the chain reached a bead more than one store holds
	// (convoy.ErrDuplicateResidence) or one whose metadata cannot be parsed
	// (beads.ErrMetadataParse), so which input the workflow has is unknown.
	InputHoldAmbiguous InputHoldReason = "ambiguous"
)

// inputAmbiguity is a chain read whose answer is ambiguous: a bead held by
// more than one store, or one whose metadata cannot be parsed. It does not
// unwrap, so convoy.MembersThrough cannot mistake it for an absent member.
type inputAmbiguity struct {
	id    string
	cause error
}

func (e *inputAmbiguity) Error() string {
	return fmt.Sprintf("bead %s is ambiguous: %v", e.id, e.cause)
}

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

	mu       sync.Mutex
	roots    map[string]rootAdmission
	teardown map[string]teardownTail
}

// teardownTail is one workflow's teardown tail (molecule.TeardownTailExclusionFromMembers),
// read once per root: the exclusion itself, and the ids of the members it
// exempts.
type teardownTail struct {
	exempts func(beads.Bead) bool
	ids     map[string]bool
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
	return &InputAdmission{
		legs:     legs,
		now:      now,
		roots:    make(map[string]rootAdmission),
		teardown: make(map[string]teardownTail),
	}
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
// is admitted without a read. A control-kind row (beadmeta.IsControlKind) and
// a teardown-tail member are admitted too, so finalization, cancellation and
// teardown complete under a held input. A read failure is returned, never
// folded into a verdict: the caller's own error policy decides what it means.
func (a *InputAdmission) Judge(ctx context.Context, row beads.Bead) (InputVerdict, error) {
	rootID := judgedRootID(row)
	if a == nil || rootID == "" {
		return InputVerdict{}, nil
	}
	verdict, err := a.judgeRoot(ctx, rootID, row)
	if err != nil || !verdict.Withheld {
		return verdict, err
	}
	tail, err := a.teardownTail(ctx, rootID, row)
	if err != nil {
		return InputVerdict{RootID: rootID}, fmt.Errorf("reading the teardown tail of workflow %s: %w", rootID, err)
	}
	if tail {
		return InputVerdict{RootID: rootID}, nil
	}
	return verdict, nil
}

// teardownTail reports whether row is a teardown-tail member of workflow
// rootID (molecule.TeardownTailExclusionFromMembers): it carries
// gc.scope_role=teardown, or shares a teardown member's step id. The step-id
// arm reads the workflow's members once per root, from the leg that holds the
// root, and only for a row that would otherwise be withheld.
func (a *InputAdmission) teardownTail(ctx context.Context, rootID string, row beads.Bead) (bool, error) {
	if row.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return true, nil
	}
	if strings.TrimSpace(row.Metadata[beadmeta.StepIDMetadataKey]) == "" {
		return false, nil
	}
	tail, err := a.readTail(ctx, rootID)
	if err != nil {
		return false, err
	}
	return tail.exempts(row), nil
}

// readTail reads workflow rootID's teardown tail, memoized per root.
func (a *InputAdmission) readTail(ctx context.Context, rootID string) (teardownTail, error) {
	a.mu.Lock()
	tail, ok := a.teardown[rootID]
	a.mu.Unlock()
	if ok {
		return tail, nil
	}
	root, err := a.locate(ctx, rootID)
	if err != nil {
		return teardownTail{}, err
	}
	members, err := beads.LiveFor(a.legs[root.leg].Store).List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: true,
		TierMode:      beads.FederatedReadTier,
	})
	if err != nil {
		return teardownTail{}, fmt.Errorf("%s store: listing workflow members: %w", a.legs[root.leg].Label, err)
	}
	tail = teardownTail{exempts: molecule.TeardownTailExclusionFromMembers(members), ids: make(map[string]bool)}
	for _, m := range members {
		if tail.exempts(m) {
			tail.ids[m.ID] = true
		}
	}
	a.mu.Lock()
	a.teardown[rootID] = tail
	a.mu.Unlock()
	return tail, nil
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
	ambiguous := func(err error) (InputVerdict, bool) {
		var amb *inputAmbiguity
		if !errors.As(err, &amb) {
			return InputVerdict{}, false
		}
		v := admit
		v.Withheld, v.Reason = true, InputHoldAmbiguous
		if amb.id != rootID && amb.id != v.ConvoyID {
			v.MemberID = amb.id
		}
		return v, true
	}
	root := row
	if rootID != row.ID {
		held, err := a.locate(ctx, rootID)
		if v, ok := ambiguous(err); ok {
			return v, nil
		}
		if errors.Is(err, beads.ErrNotFound) {
			return admit, nil
		}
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
	if v, ok := ambiguous(err); ok {
		return v, nil
	}
	if errors.Is(err, beads.ErrNotFound) {
		return admit, nil
	}
	if err != nil {
		return admit, fmt.Errorf("reading input convoy %s of workflow %s: %w", convoyID, rootID, err)
	}
	memberLegs := make(map[string]int)
	members, err := convoy.MembersThrough(beads.LiveFor(a.legs[owner.leg].Store), convoyID, true, func(id string) (beads.Bead, error) {
		held, err := a.locate(ctx, id)
		if err == nil {
			memberLegs[id] = held.leg
		}
		return held.bead, err
	})
	if v, ok := ambiguous(err); ok {
		return v, nil
	}
	if err != nil {
		return admit, fmt.Errorf("reading input of workflow %s: %w", rootID, err)
	}
	var open []beads.Bead
	for _, m := range members {
		if convoy.IsTerminalStatus(m.Status) {
			continue
		}
		if _, resolved := memberLegs[m.ID]; !resolved {
			continue
		}
		if reason := memberHold(m, a.now()); reason != "" {
			v := admit
			v.Withheld, v.Reason, v.MemberID = true, reason, m.ID
			return v, nil
		}
		open = append(open, m)
	}
	memberID, blockerID, err := a.heldPrerequisite(ctx, open, memberLegs)
	if err != nil {
		return admit, fmt.Errorf("reading the prerequisites of workflow %s's input: %w", rootID, err)
	}
	if memberID != "" {
		v := admit
		v.Withheld, v.Reason, v.MemberID, v.BlockerID = true, InputHoldPrerequisite, memberID, blockerID
		return v, nil
	}
	return admit, nil
}

// heldPrerequisite returns the first of members, in order, with a
// ready-blocking edge whose target is not released, and that target. Each
// member's edges are read from the leg that holds it (memberLegs); every
// target is judged from every copy the legs hold, as the cross-store gate
// judges a stranded row's: a target no store holds is unreleased, a capability
// ref never holds, and the denormalized IsBlocked projection is never read.
func (a *InputAdmission) heldPrerequisite(ctx context.Context, members []beads.Bead, memberLegs map[string]int) (string, string, error) {
	byLeg := make(map[int][]string)
	for _, m := range members {
		byLeg[memberLegs[m.ID]] = append(byLeg[memberLegs[m.ID]], m.ID)
	}
	edges := make(map[string][]string, len(members))
	var targets []string
	for idx, ids := range byLeg {
		deps, err := legDeps(ctx, a.legs[idx], ids)
		if err != nil {
			return "", "", err
		}
		for _, id := range ids {
			for _, dep := range deps[id] {
				target, need := judgeEdge(a.legs[idx], false, true, id, dep)
				if need != edgeVerify {
					continue
				}
				edges[id] = append(edges[id], target)
				targets = append(targets, target)
			}
		}
	}
	if len(targets) == 0 {
		return "", "", nil
	}
	copies, err := readCopies(ctx, a.legs, edgeTargets(targets, func(s string) string { return s }))
	if err != nil {
		return "", "", err
	}
	for _, m := range members {
		for _, target := range edges[m.ID] {
			if !verdictOfCopies(target, copies[target]).satisfied {
				return m.ID, target, nil
			}
		}
	}
	return "", "", nil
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

// locate reads id from every leg and returns the copy that holds it. An id no
// leg holds is beads.ErrNotFound. An id more than one store holds is
// ambiguous, unless one of them is a class binding that reserves its
// namespace, which owns it; so is an id whose metadata a leg cannot parse.
func (a *InputAdmission) locate(ctx context.Context, id string) (heldCopy, error) {
	copies, err := readCopies(ctx, a.legs, []string{id})
	if errors.Is(err, beads.ErrMetadataParse) {
		return heldCopy{}, &inputAmbiguity{id: id, cause: err}
	}
	if err != nil {
		return heldCopy{}, err
	}
	held := a.distinctCopies(copies[id])
	switch {
	case len(held) == 0:
		return heldCopy{}, fmt.Errorf("bead %s: %w", id, beads.ErrNotFound)
	case len(held) == 1:
		return held[0], nil
	}
	for _, c := range held {
		if leg := a.legs[c.leg]; leg.ClassBinding && inAnyNamespace(id, leg.ReservedPrefixes) {
			return c, nil
		}
	}
	labels := make([]string, 0, len(held))
	for _, c := range held {
		labels = append(labels, c.label)
	}
	return heldCopy{}, &inputAmbiguity{id: id, cause: &convoy.DuplicateResidenceError{ID: id, Classes: labels}}
}

// distinctCopies drops the copies a leg read from a store an earlier copy's
// leg already reads: one store federated under two legs holds one copy.
func (a *InputAdmission) distinctCopies(copies []heldCopy) []heldCopy {
	out := copies[:0:0]
	for _, c := range copies {
		if !slices.ContainsFunc(out, func(o heldCopy) bool { return beads.SameStore(a.legs[o.leg].Store, a.legs[c.leg].Store) }) {
			out = append(out, c)
		}
	}
	return out
}
