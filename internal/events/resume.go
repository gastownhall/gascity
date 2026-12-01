package events

import "fmt"

// ResumeGapReason says why a resumed watch cannot deliver every event after
// the requested cursor.
type ResumeGapReason string

// ResumeGapCursorAhead is the reason for a cursor above the log's head: the
// log is an earlier (or later, recreated) incarnation than the cursor came
// from, so every event the cursor means to skip may not exist.
const ResumeGapCursorAhead ResumeGapReason = "cursor_ahead"

// ResumeGap describes the events a resumed watch cannot deliver: delivery
// resumes after ResumeSeq, and the client's RequestedSeq was above the
// log's HeadSeq at planning time.
type ResumeGap struct {
	Reason       ResumeGapReason
	RequestedSeq uint64 // the client's cursor
	ResumeSeq    uint64 // delivery resumes after this seq
	HeadSeq      uint64 // the log head at planning time
}

// ResumePlan says where a resumed watch starts and whether any event after
// the requested cursor had to be skipped (Gap non-nil).
type ResumePlan struct {
	AfterSeq uint64     // the cursor to pass to Provider.Watch
	Gap      *ResumeGap // nil when every retained event after the cursor is deliverable
}

// PlanResumeAt plans a resume of afterSeq against a known head. afterSeq 0
// means "replay every retained event" and never gapped. afterSeq above the
// head cannot be honored: the plan resumes after the head and reports a
// cursor_ahead gap whose ResumeSeq the client must adopt as its new cursor.
// Any other cursor is deliverable as asked.
func PlanResumeAt(afterSeq, head uint64) ResumePlan {
	if afterSeq == 0 {
		return ResumePlan{AfterSeq: 0}
	}
	if afterSeq > head {
		return ResumePlan{
			AfterSeq: head,
			Gap: &ResumeGap{
				Reason:       ResumeGapCursorAhead,
				RequestedSeq: afterSeq,
				ResumeSeq:    head,
				HeadSeq:      head,
			},
		}
	}
	return ResumePlan{AfterSeq: afterSeq}
}

// PlanResume reads p.LatestSeq and plans the resume of afterSeq against it.
// A LatestSeq error is returned: the caller must fail closed rather than
// stream from an unchecked cursor.
func PlanResume(p Provider, afterSeq uint64) (ResumePlan, error) {
	head, err := p.LatestSeq()
	if err != nil {
		return ResumePlan{}, fmt.Errorf("reading latest seq to plan resume after %d: %w", afterSeq, err)
	}
	return PlanResumeAt(afterSeq, head), nil
}
