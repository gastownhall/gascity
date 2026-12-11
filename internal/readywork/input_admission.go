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
	"github.com/gastownhall/gascity/internal/storeref"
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
	// (convoy.ErrDuplicateResidence; a root only when one of its copies names
	// an input convoy) or one whose metadata cannot be parsed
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
	// RootAssignee and RootStatus are the workflow root's assignee and
	// status as the judgment read them: the row's own when the row is its
	// root, else those of the one copy of the root the legs hold. Both are
	// empty when no one copy was read (an absent or ambiguous root).
	RootAssignee string
	RootStatus   string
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
// convoy whose members are the workflow's input, and a step is withheld while
// one of them is held. It is read-only, reads every relation live across its
// legs, and memoizes each root's judgment for its own lifetime, which is one
// read, one demand pass or one hook claim tier. It is safe for concurrent use.
type InputAdmission struct {
	legs []Leg
	now  func() time.Time
	memo *admissionMemo
}

// admissionMemo is the judgments an InputAdmission shares with every judge
// opened Over it: each root's verdict, and each withheld root's teardown tail.
type admissionMemo struct {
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
// are judged against. A leg that is a standing storage refusal
// (storeref.RefusingStore) is not read: it answers every read with the city's
// verdict on its storage, not with what it holds, so a relation only it could
// hold reads absent, as one no leg holds does.
func NewInputAdmission(legs []Leg, now func() time.Time) *InputAdmission {
	if now == nil {
		now = time.Now
	}
	return &InputAdmission{
		legs: servedLegs(legs),
		now:  now,
		memo: &admissionMemo{
			roots:    make(map[string]rootAdmission),
			teardown: make(map[string]teardownTail),
		},
	}
}

// Over returns a judge that reads legs and shares a's memo: a root either
// one has judged is not read again by the other. legs must be the stores a
// reads, in the same roles; a caller that bounds each judgment by its own read
// budget (gc hook's claim tiers) opens them anew, bound to that budget, for
// every judgment, and keeps one memo across them.
func (a *InputAdmission) Over(legs []Leg) *InputAdmission {
	if a == nil {
		return nil
	}
	return &InputAdmission{legs: servedLegs(legs), now: a.now, memo: a.memo}
}

// servedLegs is legs without the ones whose store is a standing storage
// refusal.
func servedLegs(legs []Leg) []Leg {
	return slices.DeleteFunc(slices.Clone(legs), func(l Leg) bool {
		refusing, ok := beads.As[storeref.RefusingStore](l.Store)
		return ok && refusing.StorageRefusal() != nil
	})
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
	if inputConvoyID(row) != "" {
		return row.ID
	}
	return ""
}

// Judge judges row. Only an open row of a workflow is judged; every other row
// is admitted without a read. A control-kind row (beadmeta.IsControlKind) and
// a teardown-tail member are admitted too, so finalization, cancellation and
// teardown complete under a held input: a row explicitly marked teardown
// (gc.scope_role=teardown) without a read, as a control-kind row is
// (judgedRootID), so a failing input read never refuses it, and a row sharing
// a teardown member's step id once its workflow is withheld (teardownTail). A
// read failure is returned, never folded into a verdict: the caller's own
// error policy decides what it means.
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

// teardownTail reports whether row, which carries no gc.scope_role=teardown
// of its own (judgedRootID admits that row unread), is a teardown-tail member
// of workflow rootID (molecule.TeardownTailExclusionFromMembers): it shares a
// teardown member's step id. It reads the workflow's members once per root,
// from the leg that holds the root, and only for a row that would otherwise be
// withheld.
func (a *InputAdmission) teardownTail(ctx context.Context, rootID string, row beads.Bead) (bool, error) {
	if strings.TrimSpace(row.Metadata[beadmeta.StepIDMetadataKey]) == "" {
		return false, nil
	}
	tail, err := a.readTail(ctx, rootID)
	if err != nil {
		return false, err
	}
	return tail.exempts(row), nil
}

// readTail reads workflow rootID's teardown tail, memoized per root. A root
// that is ambiguous (more than one store holds it, or its metadata cannot be
// parsed) has no one member list to read the tail from: its tail is empty, so
// only an explicit gc.scope_role=teardown exempts one of its rows, and the
// withhold its ambiguity placed stands rather than failing the caller's read.
func (a *InputAdmission) readTail(ctx context.Context, rootID string) (teardownTail, error) {
	a.memo.mu.Lock()
	tail, ok := a.memo.teardown[rootID]
	a.memo.mu.Unlock()
	if ok {
		return tail, nil
	}
	tail, err := a.listTail(ctx, rootID)
	if err != nil {
		return teardownTail{}, err
	}
	a.memo.mu.Lock()
	a.memo.teardown[rootID] = tail
	a.memo.mu.Unlock()
	return tail, nil
}

// listTail lists workflow rootID's members from the leg that holds the root
// and returns its teardown tail.
func (a *InputAdmission) listTail(ctx context.Context, rootID string) (teardownTail, error) {
	root, err := a.locate(ctx, rootID)
	var amb *inputAmbiguity
	if errors.As(err, &amb) {
		return teardownTail{exempts: func(beads.Bead) bool { return false }}, nil
	}
	if err != nil {
		return teardownTail{}, err
	}
	members, err := beads.LiveFor(a.legs[root.leg].admissionReader()).List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: true,
		TierMode:      beads.FederatedReadTier,
	})
	if err != nil {
		return teardownTail{}, fmt.Errorf("%s store: listing workflow members: %w", a.legs[root.leg].Label, err)
	}
	tail := teardownTail{exempts: molecule.TeardownTailExclusionFromMembers(members), ids: make(map[string]bool)}
	for _, m := range members {
		if tail.exempts(m) {
			tail.ids[m.ID] = true
		}
	}
	return tail, nil
}

// judgeRoot judges the input of workflow rootID, memoized per root. row is
// the row being judged, which is the root itself when rootID is its id.
func (a *InputAdmission) judgeRoot(ctx context.Context, rootID string, row beads.Bead) (InputVerdict, error) {
	a.memo.mu.Lock()
	memo, ok := a.memo.roots[rootID]
	a.memo.mu.Unlock()
	if ok {
		return memo.verdict, memo.err
	}
	verdict, err := a.readRoot(ctx, rootID, row)
	if err != nil {
		verdict = InputVerdict{RootID: rootID}
	}
	if ctx.Err() == nil {
		a.memo.mu.Lock()
		a.memo.roots[rootID] = rootAdmission{verdict: verdict, err: err}
		a.memo.mu.Unlock()
	}
	return verdict, err
}

// readRoot reads the chain root -> input convoy -> members and judges the
// members. A link no leg holds is no hold, and one that is ambiguous withholds
// (unreadable).
func (a *InputAdmission) readRoot(ctx context.Context, rootID string, row beads.Bead) (InputVerdict, error) {
	admit := InputVerdict{RootID: rootID}
	root, err := a.rootOf(ctx, rootID, row)
	if err != nil {
		return admit.unreadable(err, "reading workflow root "+rootID)
	}
	admit.RootAssignee, admit.RootStatus = root.Assignee, root.Status
	convoyID := inputConvoyID(root)
	if convoyID == "" {
		return admit, nil
	}
	admit.ConvoyID = convoyID
	owner, err := a.locate(ctx, convoyID)
	if err != nil {
		return admit.unreadable(err, "reading input convoy "+convoyID+" of workflow "+rootID)
	}
	input, err := a.inputOf(ctx, owner, convoyID)
	if err != nil {
		return admit.unreadable(err, "reading input of workflow "+rootID)
	}
	return a.judgeInput(ctx, admit, input)
}

// unreadable is v's answer to a chain read that failed with err, what naming
// the read: withheld as ambiguous when the read reached an ambiguous bead, the
// admitting v when the bead is absent (a relation no leg holds is no hold),
// and err otherwise.
func (v InputVerdict) unreadable(err error, what string) (InputVerdict, error) {
	var amb *inputAmbiguity
	switch {
	case errors.As(err, &amb):
		v.Withheld, v.Reason = true, InputHoldAmbiguous
		if amb.id != v.RootID && amb.id != v.ConvoyID {
			v.MemberID = amb.id
		}
		return v, nil
	case errors.Is(err, beads.ErrNotFound):
		return v, nil
	}
	return v, fmt.Errorf("%s: %w", what, err)
}

// rootOf returns workflow root rootID as the leg that holds it reads it; row
// is the row being judged, which is the root itself when rootID is its id. A
// root more than one store holds is ambiguous only when one of its copies
// names an input convoy: a root none of whose copies names one has no input to
// withhold its steps on, wherever it lives (a migration's copy of a workflow
// tree, before its clear, holds it twice), and reads as the zero bead, a root
// with no input and no one copy.
func (a *InputAdmission) rootOf(ctx context.Context, rootID string, row beads.Bead) (beads.Bead, error) {
	if rootID == row.ID {
		return row, nil
	}
	copies, err := a.copiesOf(ctx, rootID)
	if err != nil {
		return beads.Bead{}, err
	}
	root, err := a.resident(rootID, copies)
	var amb *inputAmbiguity
	if errors.As(err, &amb) && !slices.ContainsFunc(copies, func(c heldCopy) bool { return inputConvoyID(c.bead) != "" }) {
		return beads.Bead{}, nil
	}
	if err != nil {
		return beads.Bead{}, err
	}
	return root.bead, nil
}

// inputConvoyID is the input convoy a workflow root names, or "".
func inputConvoyID(root beads.Bead) string {
	return strings.TrimSpace(root.Metadata[beadmeta.InputConvoyIDMetadataKey])
}

// workflowInput is a workflow's input as admission judges it: its open
// members in convoy order, the leg that holds each, and the ids of every member
// the convoy names, closed and unresolved ones included.
type workflowInput struct {
	open    []beads.Bead
	legs    map[string]int
	members map[string]bool
}

// inputOf lists the members of input convoy convoyID, which owner holds: each
// tracked member read from the leg that holds it, and each legacy child (the
// parent-child form convoy.MembersThrough also lists) from the convoy's own
// leg, which holds it. A tracked member no leg holds is an unresolved
// placeholder (convoy.IsUnresolvedTrackedItem) and places no hold.
func (a *InputAdmission) inputOf(ctx context.Context, owner heldCopy, convoyID string) (workflowInput, error) {
	in := workflowInput{legs: make(map[string]int), members: make(map[string]bool)}
	members, err := convoy.MembersThrough(beads.LiveFor(a.legs[owner.leg].admissionReader()), convoyID, true, func(id string) (beads.Bead, error) {
		held, err := a.locate(ctx, id)
		if err == nil {
			in.legs[id] = held.leg
		}
		return held.bead, err
	})
	if err != nil {
		return workflowInput{}, err
	}
	for _, m := range members {
		in.members[m.ID] = true
		if convoy.IsTerminalStatus(m.Status) || convoy.IsUnresolvedTrackedItem(m) {
			continue
		}
		if _, tracked := in.legs[m.ID]; !tracked {
			in.legs[m.ID] = owner.leg
		}
		in.open = append(in.open, m)
	}
	return in, nil
}

// judgeInput judges a workflow's input: withheld by the first open member, in
// convoy order, that places a hold of its own (memberHold), else by the first
// with an unreleased prerequisite (heldPrerequisite), else admitted.
func (a *InputAdmission) judgeInput(ctx context.Context, admit InputVerdict, in workflowInput) (InputVerdict, error) {
	now := a.now()
	for _, m := range in.open {
		if reason := memberHold(m, now); reason != "" {
			v := admit
			v.Withheld, v.Reason, v.MemberID = true, reason, m.ID
			return v, nil
		}
	}
	memberID, blockerID, err := a.heldPrerequisite(ctx, in)
	if err != nil {
		return admit, fmt.Errorf("reading the prerequisites of workflow %s's input: %w", admit.RootID, err)
	}
	if memberID == "" {
		return admit, nil
	}
	v := admit
	v.Withheld, v.Reason, v.MemberID, v.BlockerID = true, InputHoldPrerequisite, memberID, blockerID
	return v, nil
}

// heldPrerequisite returns the first of the input's open members, in order,
// with a ready-blocking edge whose target is not released, and that target.
// An edge to another member of the same input is not the workflow's
// prerequisite: the order among its members is the workflow's own to run, and
// a step that must run before one member can close would otherwise wait on
// that member forever. A per-member workflow (a drain's item root, whose unit
// convoy names only its own member) still waits on the edge. Each member's
// edges are read from the leg that holds it; every target is judged from every
// copy the legs hold, as the cross-store gate judges a stranded row's: a
// target no store holds is unreleased, a capability ref never holds, and the
// denormalized IsBlocked projection is never read.
func (a *InputAdmission) heldPrerequisite(ctx context.Context, in workflowInput) (string, string, error) {
	edges, targets, err := a.prerequisiteEdges(ctx, in)
	if err != nil || len(targets) == 0 {
		return "", "", err
	}
	copies, err := readCopiesVia(ctx, a.legs, Leg.admissionReader, edgeTargets(targets, func(s string) string { return s }))
	if err != nil {
		return "", "", err
	}
	for _, m := range in.open {
		for _, target := range edges[m.ID] {
			if !verdictOfCopies(target, copies[target]).satisfied {
				return m.ID, target, nil
			}
		}
	}
	return "", "", nil
}

// prerequisiteEdges reads the ready-blocking edges of the input's open
// members that need a verdict, each from the leg that holds the member, and
// returns them by member with every target they name. An edge to a member of
// the input itself is left out (heldPrerequisite).
func (a *InputAdmission) prerequisiteEdges(ctx context.Context, in workflowInput) (map[string][]string, []string, error) {
	byLeg := make(map[int][]string)
	for _, m := range in.open {
		byLeg[in.legs[m.ID]] = append(byLeg[in.legs[m.ID]], m.ID)
	}
	edges := make(map[string][]string, len(in.open))
	var targets []string
	for idx, ids := range byLeg {
		deps, err := legDepsVia(ctx, a.legs[idx].Label, a.legs[idx].admissionReader(), ids)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range ids {
			for _, dep := range deps[id] {
				target, need := judgeEdge(a.legs[idx], false, true, id, dep)
				if need != edgeVerify || in.members[target] {
					continue
				}
				edges[id] = append(edges[id], target)
				targets = append(targets, target)
			}
		}
	}
	return edges, targets, nil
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

// locate reads id from every leg and returns the copy that holds it
// (resident).
func (a *InputAdmission) locate(ctx context.Context, id string) (heldCopy, error) {
	copies, err := a.copiesOf(ctx, id)
	if err != nil {
		return heldCopy{}, err
	}
	return a.resident(id, copies)
}

// copiesOf reads id from every leg and returns the distinct copies the legs
// hold. An id whose metadata a leg cannot parse is ambiguous.
func (a *InputAdmission) copiesOf(ctx context.Context, id string) ([]heldCopy, error) {
	copies, err := readCopiesVia(ctx, a.legs, Leg.admissionReader, []string{id})
	if errors.Is(err, beads.ErrMetadataParse) {
		return nil, &inputAmbiguity{id: id, cause: err}
	}
	if err != nil {
		return nil, err
	}
	return a.distinctCopies(copies[id]), nil
}

// resident returns the copy of id, among held, that holds it. An id no leg
// holds is beads.ErrNotFound. An id more than one store holds is ambiguous,
// unless one of them is a class binding that reserves its namespace, which
// owns it.
func (a *InputAdmission) resident(id string, held []heldCopy) (heldCopy, error) {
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
		if !slices.ContainsFunc(out, func(o heldCopy) bool {
			return beads.SameStore(a.legs[o.leg].admissionReader(), a.legs[c.leg].admissionReader())
		}) {
			out = append(out, c)
		}
	}
	return out
}
