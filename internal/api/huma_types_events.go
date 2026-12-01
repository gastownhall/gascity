package api

// Per-domain Huma input/output types for the events handler
// group. Split out of the original huma_types.go; mirrors the layout
// of huma_handlers_events.go.

import (
	"strconv"
	"time"

	"github.com/gastownhall/gascity/internal/events"
)

// --- Event types ---

// EventListInput is the Huma input for GET /v0/city/{cityName}/events.
type EventListInput struct {
	CityScope
	BlockingParam
	PaginationParam
	Type  string `query:"type" required:"false" doc:"Filter by event type."`
	Actor string `query:"actor" required:"false" doc:"Filter by actor."`
	Since string `query:"since" required:"false" doc:"Filter events since duration ago (Go duration string, e.g. 5m)."`
}

// EventEmitRequest is the request body for POST /v0/city/{cityName}/events.
type EventEmitRequest struct {
	Type    string `json:"type" doc:"Event type." minLength:"1"`
	Actor   string `json:"actor" doc:"Actor that produced the event." minLength:"1"`
	Subject string `json:"subject,omitempty" doc:"Event subject."`
	Message string `json:"message,omitempty" doc:"Event message."`
}

// EventEmitInput is the Huma input for POST /v0/city/{cityName}/events.
type EventEmitInput struct {
	CityScope
	IdempotencyKey string `header:"Idempotency-Key" required:"false" doc:"Idempotency key for safe retries."`
	Body           EventEmitRequest
}

// EventEmitOutput is the response body for POST /v0/events.
type EventEmitOutput struct {
	Body struct {
		Status string `json:"status" doc:"Operation result." example:"recorded"`
	}
}

// EventRotateInput is the Huma input for POST /v0/city/{cityName}/events/rotate.
type EventRotateInput struct {
	CityScope
	Wait bool `query:"wait" required:"false" doc:"Wait for archive compression to complete before returning."`
}

// EventRotateArchive describes the archive produced by a successful force
// rotation.
type EventRotateArchive struct {
	Path              string `json:"path" doc:"Absolute path to the archive."`
	FirstSeq          uint64 `json:"first_seq" doc:"First event sequence included in the archive."`
	LastSeq           uint64 `json:"last_seq" doc:"Last event sequence included in the archive."`
	CompressionStatus string `json:"compression_status" enum:"pending,complete" doc:"Archive compression status."`
}

// EventRotateAnchor describes the events.rotated anchor event written to the
// new active log after a successful force rotation.
type EventRotateAnchor struct {
	Seq  uint64    `json:"seq" doc:"Anchor event sequence."`
	Type string    `json:"type" doc:"Anchor event type." example:"events.rotated"`
	Ts   time.Time `json:"ts" doc:"Anchor event timestamp."`
}

// EventRotateResponse is the response body for POST
// /v0/city/{cityName}/events/rotate.
type EventRotateResponse struct {
	Rotated     bool                `json:"rotated" doc:"Whether an archive was produced."`
	Reason      string              `json:"reason,omitempty" doc:"No-op reason when rotated is false."`
	Archive     *EventRotateArchive `json:"archive,omitempty" doc:"Archive metadata when rotated is true."`
	AnchorEvent *EventRotateAnchor  `json:"anchor_event,omitempty" doc:"Anchor event metadata when rotated is true."`
}

// EventRotateOutput wraps EventRotateResponse for Huma.
type EventRotateOutput struct {
	Body EventRotateResponse
}

// EventStreamInput is the Huma input for GET /v0/city/{cityName}/events/stream.
type EventStreamInput struct {
	CityScope
	AfterSeq    string `query:"after_seq" required:"false" doc:"Reconnect position: only deliver events after this sequence number. Omit after_seq and Last-Event-ID to start at the current city event head."`
	LastEventID string `header:"Last-Event-ID" required:"false" doc:"SSE reconnect position from the last received event ID. Omit Last-Event-ID and after_seq to start at the current city event head."`
}

// EventStreamResetEvent is the stream_reset frame of the city event stream.
// It is the first frame a stream sends when the resume cursor cannot be
// honored exactly, so the client never silently misses events: the frame's
// SSE id and ResumeSeq are the stream's new position, and the client treats
// everything it derived from the stream before the reset as possibly
// incomplete and resynchronizes from a snapshot (docs/reference/api.md
// "Event Contract").
type EventStreamResetEvent struct {
	Reason       string `json:"reason" enum:"cursor_ahead" doc:"Why the resume cursor could not be honored. Clients must treat an unknown reason as a generic reset."`
	RequestedSeq uint64 `json:"requested_seq" doc:"The resume cursor the client asked for."`
	ResumeSeq    uint64 `json:"resume_seq" doc:"Delivery continues after this seq; adopt it as the resume cursor (EventSource gets it from the frame id)." `
	HeadSeq      uint64 `json:"head_seq" doc:"The city event log head at reset time."`
}

// wireResetReason maps a domain resume-gap reason onto its wire enum value.
// The switch is exhaustive over the domain's known reasons; an unknown reason
// (a newer server and an older client disagreeing) maps to a value outside
// the enum, which the wire contract tells clients to treat as a generic
// reset.
func wireResetReason(r events.ResumeGapReason) string {
	switch r {
	case events.ResumeGapCursorAhead:
		return "cursor_ahead"
	default:
		return "reset"
	}
}

// newEventStreamResetEvent builds the city wire frame of a resume gap.
func newEventStreamResetEvent(gap events.ResumeGap) EventStreamResetEvent {
	return EventStreamResetEvent{
		Reason:       wireResetReason(gap.Reason),
		RequestedSeq: gap.RequestedSeq,
		ResumeSeq:    gap.ResumeSeq,
		HeadSeq:      gap.HeadSeq,
	}
}

// TaggedEventStreamResetEvent is the stream_reset frame of the supervisor
// event stream: the city-scoped reset naming the city whose cursor component
// could not be honored. The resume contract is EventStreamResetEvent's, per
// city; only that city's stream state is incomplete.
type TaggedEventStreamResetEvent struct {
	City         string `json:"city" doc:"The city whose cursor component could not be honored; only that city's stream state is incomplete."`
	Reason       string `json:"reason" enum:"cursor_ahead" doc:"Why the city's cursor component could not be honored. Clients must treat an unknown reason as a generic reset."`
	RequestedSeq uint64 `json:"requested_seq" doc:"The city's cursor component the client asked for."`
	ResumeSeq    uint64 `json:"resume_seq" doc:"Delivery for the city continues after this seq; adopt it as the city's resume cursor (the composite SSE id already carries it)."`
	HeadSeq      uint64 `json:"head_seq" doc:"The city event log head at reset time."`
}

// newTaggedEventStreamResetEvent builds the supervisor wire frame of a resume
// gap for one city.
func newTaggedEventStreamResetEvent(city string, gap events.ResumeGap) TaggedEventStreamResetEvent {
	return TaggedEventStreamResetEvent{
		City:         city,
		Reason:       wireResetReason(gap.Reason),
		RequestedSeq: gap.RequestedSeq,
		ResumeSeq:    gap.ResumeSeq,
		HeadSeq:      gap.HeadSeq,
	}
}

// HeartbeatEvent is an empty event emitted periodically on SSE streams to keep
// the connection alive through proxies. Clients can ignore this event type.
type HeartbeatEvent struct {
	Timestamp string `json:"timestamp" doc:"ISO 8601 timestamp when the heartbeat was sent."`
}

// SessionActivityEvent reports the current activity state of a session stream.
// Emitted whenever the session transitions between idle and in-turn states.
// It is derived from the transcript whatever the city's program_status switch
// says; the session program's own status reaches the stream as the
// program_status frame (SessionProgramStatusEvent).
type SessionActivityEvent struct {
	Activity string `json:"activity" doc:"Session activity state: 'idle' or 'in-turn', derived from the transcript under every program_status switch. The session program's own status arrives in the program_status frame." example:"idle"`
}

// SessionPendingClearedEvent reports that a previously pending interaction is
// no longer awaiting a response.
type SessionPendingClearedEvent struct {
	RequestID string `json:"request_id" doc:"Request ID of the interaction that was cleared."`
}

// resolveAfterSeq returns the reconnect position from Last-Event-ID or after_seq.
func (e *EventStreamInput) resolveAfterSeq() uint64 {
	if e.LastEventID != "" {
		if n, err := strconv.ParseUint(e.LastEventID, 10, 64); err == nil {
			return n
		}
	}
	if e.AfterSeq != "" {
		if n, err := strconv.ParseUint(e.AfterSeq, 10, 64); err == nil {
			return n
		}
	}
	return 0
}
