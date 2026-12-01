package api

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/events"
)

// streamResetReasonCursorAhead is the wire reason for
// events.ResumeGapCursorAhead.
const streamResetReasonCursorAhead = "cursor_ahead"

// EventStreamResetEvent is the stream_reset frame of the city event stream. It
// is sent once, before any event, when the resume cursor cannot be honored.
type EventStreamResetEvent struct {
	Reason       string `json:"reason" enum:"cursor_ahead" doc:"Why the cursor could not be honored. Clients must treat an unknown reason as a generic reset."`
	RequestedSeq uint64 `json:"requested_seq" doc:"The resume cursor the client sent."`
	ResumeSeq    uint64 `json:"resume_seq" doc:"Delivery continues after this seq; adopt it as the resume cursor."`
	HeadSeq      uint64 `json:"head_seq" doc:"The city event log's head when the stream resumed."`
}

// streamResetReason maps a domain resume-gap reason onto its wire reason.
func streamResetReason(reason events.ResumeGapReason) (string, error) {
	switch reason {
	case events.ResumeGapCursorAhead:
		return streamResetReasonCursorAhead, nil
	default:
		return "", fmt.Errorf("unmapped resume gap reason %q", reason)
	}
}

// eventStreamResetFrom projects a resume gap onto the city stream's
// stream_reset frame.
func eventStreamResetFrom(gap events.ResumeGap) (EventStreamResetEvent, error) {
	reason, err := streamResetReason(gap.Reason)
	if err != nil {
		return EventStreamResetEvent{}, err
	}
	return EventStreamResetEvent{
		Reason:       reason,
		RequestedSeq: gap.RequestedSeq,
		ResumeSeq:    gap.ResumeSeq,
		HeadSeq:      gap.HeadSeq,
	}, nil
}
