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

// TaggedEventStreamResetEvent is the stream_reset frame of the supervisor
// event stream. It is sent before any event of City delivered after the
// reset, when that city's component of the resume cursor cannot be honored.
type TaggedEventStreamResetEvent struct {
	City         string `json:"city" doc:"The city whose cursor component was reset."`
	Reason       string `json:"reason" enum:"cursor_ahead" doc:"Why the city's cursor component could not be honored. Clients must treat an unknown reason as a generic reset."`
	RequestedSeq uint64 `json:"requested_seq" doc:"The city's cursor component the stream could not honor."`
	ResumeSeq    uint64 `json:"resume_seq" doc:"Delivery of the city's events continues after this seq; the frame's id carries it as the city's cursor component."`
	HeadSeq      uint64 `json:"head_seq" doc:"The city event log's head when the stream resumed the city."`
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

// taggedEventStreamResetFrom projects a city's resume gap onto the supervisor
// stream's stream_reset frame.
func taggedEventStreamResetFrom(city string, gap events.ResumeGap) (TaggedEventStreamResetEvent, error) {
	frame, err := eventStreamResetFrom(gap)
	if err != nil {
		return TaggedEventStreamResetEvent{}, err
	}
	return TaggedEventStreamResetEvent{
		City:         city,
		Reason:       frame.Reason,
		RequestedSeq: frame.RequestedSeq,
		ResumeSeq:    frame.ResumeSeq,
		HeadSeq:      frame.HeadSeq,
	}, nil
}
