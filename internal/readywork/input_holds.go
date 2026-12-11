package readywork

import (
	"context"
	"errors"
	"fmt"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// ErrInputUnjudged is InputHolds.Judge's answer for a row whose workflow the
// recording did not judge.
var ErrInputUnjudged = errors.New("workflow input not judged by the recording")

// InputHolds is InputAdmission's judgment of a set of workflows, recorded as
// data for a reader that applies it later without reading: the controller's
// v2 demand pass does no remote I/O, so the external-reads lane judges the
// workflows of each leg's ready rows (InputAdmission.Record) and the pass
// applies the recording (Judge). It holds no function or error values, so two
// recordings of one judgment compare equal.
type InputHolds struct {
	// Admitted names the workflow roots whose input admits their steps.
	Admitted map[string]bool
	// Held is the workflow roots whose input withholds their steps.
	Held map[string]InputHeldRoot
	// Errored is the workflow roots whose judgment failed, with the failure.
	Errored map[string]string
}

// InputHeldRoot is one withheld workflow in an InputHolds: the verdict its
// steps take, and the ids of its teardown-tail members, which stay admitted.
type InputHeldRoot struct {
	Verdict InputVerdict
	Tail    map[string]bool
}

// Record judges the workflow of every row in rows that InputAdmission.Judge
// would read for (judgedRootID), once per workflow, and returns the judgment
// as InputHolds. A withheld workflow's teardown tail is read with it. A failed
// judgment is recorded against its workflow, never folded into a verdict.
func (a *InputAdmission) Record(ctx context.Context, rows []beads.Bead) InputHolds {
	var holds InputHolds
	for _, row := range rows {
		rootID := judgedRootID(row)
		if rootID == "" || holds.judged(rootID) {
			continue
		}
		verdict, err := a.judgeRoot(ctx, rootID, row)
		var tail teardownTail
		if err == nil && verdict.Withheld {
			if tail, err = a.readTail(ctx, rootID); err != nil {
				err = fmt.Errorf("reading the teardown tail of workflow %s: %w", rootID, err)
			}
		}
		switch {
		case err != nil:
			if holds.Errored == nil {
				holds.Errored = make(map[string]string)
			}
			holds.Errored[rootID] = err.Error()
		case verdict.Withheld:
			if holds.Held == nil {
				holds.Held = make(map[string]InputHeldRoot)
			}
			holds.Held[rootID] = InputHeldRoot{Verdict: verdict, Tail: tail.ids}
		default:
			if holds.Admitted == nil {
				holds.Admitted = make(map[string]bool)
			}
			holds.Admitted[rootID] = true
		}
	}
	return holds
}

// Judge applies the recorded judgment to row as InputAdmission.Judge would:
// only a row Judge reads for is judged (judgedRootID: an explicit teardown row
// is admitted without a lookup, whatever the recording holds for its
// workflow), and a teardown-tail member of a withheld workflow is admitted. A
// row whose workflow the recording did not judge is ErrInputUnjudged, and one
// whose judgment failed is that failure; both carry the admitting verdict, so
// the caller's own error policy decides what they mean.
func (h InputHolds) Judge(row beads.Bead) (InputVerdict, error) {
	rootID := judgedRootID(row)
	if rootID == "" {
		return InputVerdict{}, nil
	}
	admit := InputVerdict{RootID: rootID}
	if held, ok := h.Held[rootID]; ok {
		if held.Tail[row.ID] {
			return admit, nil
		}
		return held.Verdict, nil
	}
	if h.Admitted[rootID] {
		return admit, nil
	}
	if cause, ok := h.Errored[rootID]; ok {
		return admit, fmt.Errorf("judging the input of workflow %s: %s", rootID, cause)
	}
	return admit, fmt.Errorf("workflow %s: %w", rootID, ErrInputUnjudged)
}

// judged reports whether the recording holds a judgment of rootID.
func (h InputHolds) judged(rootID string) bool {
	_, held := h.Held[rootID]
	_, errored := h.Errored[rootID]
	return held || errored || h.Admitted[rootID]
}

// judgedRootID is the workflow root whose input judges row, or "" for a row
// InputAdmission admits without a read: one that is not open, not part of a
// workflow, of a control kind, or explicitly marked teardown
// (gc.scope_role=teardown). A teardown row is admitted under any input, so
// its verdict needs no read, and an input store that cannot be read never
// stalls the cleanup the exemption exists to keep moving.
func judgedRootID(row beads.Bead) string {
	if row.Status != "open" || beadmeta.IsControlKind(row.Metadata[beadmeta.KindMetadataKey]) ||
		row.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return ""
	}
	return WorkflowRootID(row)
}
