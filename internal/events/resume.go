package events

import "fmt"

// ResumeGapReason says why a resumed watch cannot deliver every event after
// the client's cursor.
type ResumeGapReason string

// ResumeGapCursorAhead means the cursor is above the log's head, as when the log
// was recreated (a city recreated under the same name) after the client last
// read it. Events up to the cursor in the new log would otherwise be dropped
// as already delivered.
const ResumeGapCursorAhead ResumeGapReason = "cursor_ahead"

// ResumeGapReasons lists every ResumeGapReason, so projections can check that
// each one maps onto their wire.
var ResumeGapReasons = []ResumeGapReason{ResumeGapCursorAhead}

// ResumeGap describes events a resumed watch cannot deliver.
type ResumeGap struct {
	Reason       ResumeGapReason
	RequestedSeq uint64 // the client's cursor
	ResumeSeq    uint64 // delivery resumes after this seq
	HeadSeq      uint64 // LatestSeq at planning time
}

// ResumePlan is where a resumed watch starts.
type ResumePlan struct {
	AfterSeq uint64     // pass to Provider.Watch
	Gap      *ResumeGap // nil when every event after the cursor is deliverable
}

// PlanResumeAt plans a resume of afterSeq against a log whose head is head.
// A zero cursor asks for the retained history and is always honored. A
// cursor above the head cannot be: the plan resumes from the head and reports
// the gap so the caller can tell its client.
func PlanResumeAt(afterSeq, head uint64) ResumePlan {
	if afterSeq <= head {
		return ResumePlan{AfterSeq: afterSeq}
	}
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

// PlanResume reads p's head and plans a resume of afterSeq against it.
func PlanResume(p Provider, afterSeq uint64) (ResumePlan, error) {
	head, err := p.LatestSeq()
	if err != nil {
		return ResumePlan{}, fmt.Errorf("planning resume after seq %d: %w", afterSeq, err)
	}
	return PlanResumeAt(afterSeq, head), nil
}
