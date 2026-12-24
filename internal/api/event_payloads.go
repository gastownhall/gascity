package api

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/pendingwatch"
	"github.com/gastownhall/gascity/internal/session"

	// Blank import: emergency's init() registers emergency.Record as the payload
	// type for EmergencySignaled and EmergencyAcked events.
	_ "github.com/gastownhall/gascity/internal/emergency"

	// Blank import: storebinding's init() registers one payload for the four
	// storage.binding.* outcomes. The api package never names the type — the
	// payload travels as JSON through events.Event.Payload — so the import
	// exists solely to fire the registration before the registry-coverage
	// tests run.
	_ "github.com/gastownhall/gascity/internal/storebinding"
)

// API-layer event payload types. Every API emitter takes one of these
// typed structs (or one defined in internal/extmsg) via the sealed
// events.Payload interface rather than map[string]any (Principle 7).
// The event bus stores payloads as []byte for domain-agnostic
// transport (Principle 4 edge case); the SSE projection uses the
// central events registry to decode the bytes back into the typed Go
// variant before emitting on the typed /v0/events/stream wire schema.

// MailEventPayload is the shape of every mail.* event payload
// (MailSent, MailRead, MailArchived, MailMarkedRead, MailMarkedUnread,
// MailReplied, MailDeleted). Message is nil for mark/archive/delete
// events; present for send/reply events.
type MailEventPayload struct {
	Rig     string        `json:"rig"`
	Message *mail.Message `json:"message,omitempty"`
}

// IsEventPayload marks MailEventPayload as an events.Payload variant.
func (MailEventPayload) IsEventPayload() {}

// Operation constants used by RequestFailedPayload.
const (
	RequestOperationCityCreate     = "city.create"
	RequestOperationCityUnregister = "city.unregister"
	RequestOperationSessionCreate  = "session.create"
	RequestOperationSessionMessage = "session.message"
	RequestOperationSessionSubmit  = "session.submit"
	RequestOperationRigCreate      = "rig.create"
)

// --- Typed async request result payloads ---
//
// 5 success types (one per operation, fully typed) + 1 shared failure
// type. The event type encodes operation and outcome; no string
// discriminator fields on success payloads.

// CityCreateSucceededPayload is emitted on request.result.city.create.
type CityCreateSucceededPayload struct {
	RequestID string `json:"request_id" doc:"Correlation ID from the 202 response."`
	Name      string `json:"name" doc:"Resolved city name."`
	Path      string `json:"path" doc:"Resolved absolute city directory path."`
}

// IsEventPayload marks CityCreateSucceededPayload as an events.Payload variant.
func (CityCreateSucceededPayload) IsEventPayload() {}

// CityUnregisterSucceededPayload is emitted on request.result.city.unregister.
type CityUnregisterSucceededPayload struct {
	RequestID string `json:"request_id" doc:"Correlation ID from the 202 response."`
	Name      string `json:"name" doc:"City name that was unregistered."`
	Path      string `json:"path" doc:"Absolute city directory path."`
}

// IsEventPayload marks CityUnregisterSucceededPayload as an events.Payload variant.
func (CityUnregisterSucceededPayload) IsEventPayload() {}

// SessionCreateSucceededPayload is emitted on request.result.session.create.
type SessionCreateSucceededPayload struct {
	RequestID string          `json:"request_id" doc:"Correlation ID from the 202 response."`
	Session   sessionResponse `json:"session" doc:"Full session state as returned by GET /session/{id}. For session.create, this result is emitted only after the session has left creating and can accept normal metadata and lifecycle commands."`
}

// IsEventPayload marks SessionCreateSucceededPayload as an events.Payload variant.
func (SessionCreateSucceededPayload) IsEventPayload() {}

// SessionMessageSucceededPayload is emitted on request.result.session.message.
type SessionMessageSucceededPayload struct {
	RequestID          string          `json:"request_id" doc:"Correlation ID from the 202 response."`
	SessionID          string          `json:"session_id" doc:"Session ID that received the message."`
	Queued             bool            `json:"queued" doc:"True when the message was queued rather than delivered: the session is held (or not running) and the message waits for its next run, expiring after 24h."`
	WillStart          *bool           `json:"will_start,omitempty" doc:"Present when the message was queued because the session is not running or is held: whether the controller will start it to deliver the message. False means it will not; will_not_start_reason says why, with the remedy. When the conversation lane delivers messages it is read as the request's settle window ends, and resume: true does not start a session the controller will not start."`
	WillNotStartReason string          `json:"will_not_start_reason,omitempty" doc:"Why the controller will not start the session for a queued message, with the remedy."`
	Op                 *ConversationOp `json:"op,omitempty" doc:"The operation the request was recorded as, when it was; on a replay of a finished request the will_start fields are absent."`
}

// IsEventPayload marks SessionMessageSucceededPayload as an events.Payload variant.
func (SessionMessageSucceededPayload) IsEventPayload() {}

// SessionSubmitSucceededPayload is emitted on request.result.session.submit.
type SessionSubmitSucceededPayload struct {
	RequestID          string                  `json:"request_id" doc:"Correlation ID from the 202 response."`
	SessionID          string                  `json:"session_id" doc:"Session ID that received the submission."`
	Queued             bool                    `json:"queued" doc:"Whether the message was queued for later delivery."`
	Intent             string                  `json:"intent" doc:"Resolved submit intent (default, follow_up, interrupt_now). When the conversation lane delivers messages a follow_up resolves to default: the lane delivers both at the session's boundary."`
	WillStart          *bool                   `json:"will_start,omitempty" doc:"Present when the message was queued because the session is not running or is held: whether the controller will start it to deliver the message. False means it will not; will_not_start_reason says why, with the remedy. When the conversation lane delivers messages it is read as the request's settle window ends, and resume: true does not start a session the controller will not start."`
	WillNotStartReason string                  `json:"will_not_start_reason,omitempty" doc:"Why the controller will not start the session for a queued message, with the remedy."`
	Interrupt          *SessionSubmitInterrupt `json:"interrupt,omitempty" doc:"What an interrupt_now did about the running turn, on a runtime that reports turns. Absent when no turn fence ran."`
	Op                 *ConversationOp         `json:"op,omitempty" doc:"The operation the request was recorded as, when it was; on a replay of a finished request the will_start and interrupt fields are absent."`
}

// SessionSubmitInterrupt is what a turn-fenced interrupt_now did about the
// turn it targeted (session.TurnInterruptReport).
type SessionSubmitInterrupt struct {
	Outcome     string `json:"outcome" enum:"settled,no_turn,stale,unsettled,unavailable" doc:"settled: the interrupt was sent and the turn ended; no_turn: no turn ran, nothing was sent; stale: the sighted turn ended or was replaced, or its agent is down, nothing was sent; unsettled: the interrupt was sent but the turn was not seen to end in time; unavailable: a read or the interrupt failed, nothing is known to have been sent."`
	TurnID      string `json:"turn_id,omitempty" doc:"The turn the interrupt targeted, when one was sighted."`
	Degradation string `json:"degradation,omitempty" doc:"unfenced_interrupt when the runtime accepted the interrupt without fencing it to that turn."`
}

// IsEventPayload marks SessionSubmitSucceededPayload as an events.Payload variant.
func (SessionSubmitSucceededPayload) IsEventPayload() {}

// RigCreateSucceededPayload is emitted on request.result.rig.create — the
// terminal success of a server-side async rig add (POST /v0/city/{n}/rigs with
// a git_url). It carries the correlation id plus the resolved rig identity a
// watcher needs to confirm the provision without a follow-up GET.
type RigCreateSucceededPayload struct {
	RequestID     string `json:"request_id" doc:"Correlation ID from the 202 response."`
	Rig           string `json:"rig" doc:"Rig name that was provisioned."`
	Prefix        string `json:"prefix" doc:"Resolved session-name prefix."`
	DefaultBranch string `json:"default_branch" doc:"Resolved mainline branch."`
}

// IsEventPayload marks RigCreateSucceededPayload as an events.Payload variant.
func (RigCreateSucceededPayload) IsEventPayload() {}

// RigProvisionProgressPayload is emitted on rig.provision.progress, one per
// provisioning step. RequestID lets watchers filter a single async rig-add on
// the shared city stream. Step/Detail/Warn are a 1:1 projection of
// rig.ProvisionStep.
type RigProvisionProgressPayload struct {
	RequestID string `json:"request_id,omitempty" doc:"Correlation ID from the 202 response (empty on sync 201 provisions)."`
	Rig       string `json:"rig" doc:"Rig name being provisioned."`
	Step      string `json:"step" doc:"Provisioning step that completed (clone, beads-init, packs, config, routes, …)."`
	Detail    string `json:"detail,omitempty" doc:"Human-readable step detail."`
	Warn      bool   `json:"warn,omitempty" doc:"True when the step reports a warn-and-continue condition."`
}

// IsEventPayload marks RigProvisionProgressPayload as an events.Payload variant.
func (RigProvisionProgressPayload) IsEventPayload() {}

// WebhookReceivedPayload is the webhook.received event body — emitted on every
// accepted, authentic delivery (dispatched, deduped, or no-match). It doubles as
// the value the receiver hands the WebhookEventSink. It deliberately carries no
// secret, signature, or body: the provider delivery id (DedupID) and a raw-body
// byte count (BodySize) are the only delivery-derived fields.
type WebhookReceivedPayload struct {
	Webhook    string `json:"webhook" doc:"Configured webhook name that received the delivery."`
	Scheme     string `json:"scheme,omitempty" doc:"Verifier scheme (github-hmac-sha256, slack-v0, …)."`
	EventType  string `json:"event_type,omitempty" doc:"Provider event type surfaced by the scheme (e.g. pull_request)."`
	DedupID    string `json:"dedup_id,omitempty" doc:"Provider delivery id used for dedup (or a body hash when the scheme carries none)."`
	Deduped    bool   `json:"deduped" doc:"True when this delivery was a duplicate and was NOT dispatched."`
	Matched    bool   `json:"matched" doc:"True when a [[webhook.rule]] matched the delivery."`
	Dispatched bool   `json:"dispatched" doc:"True when an order was launched for this delivery."`
	RuleIndex  int    `json:"rule_index" doc:"Matched rule index, or -1 when no rule matched."`
	Order      string `json:"order,omitempty" doc:"Target order name when a rule matched."`
	Rig        string `json:"rig,omitempty" doc:"Target rig when the matched rule scoped one."`
	ScopedName string `json:"scoped_name,omitempty" doc:"Rig-qualified name of the fired order."`
	TrackingID string `json:"tracking_id,omitempty" doc:"Tracking bead id for the dispatch, when fired."`
	BodySize   int    `json:"body_size" doc:"Raw request body size in bytes (never the body itself)."`
}

// IsEventPayload marks WebhookReceivedPayload as an events.Payload variant.
func (WebhookReceivedPayload) IsEventPayload() {}

// WebhookRejectedPayload is the webhook.rejected event body — emitted on every
// refused delivery. Reason is a stable enum (see the reason* constants); the
// payload carries enough to debug WITHOUT leaking the secret, signature, or body.
type WebhookRejectedPayload struct {
	Webhook   string `json:"webhook" doc:"Configured webhook name (empty only for unresolved routes, which are not evented)."`
	Scheme    string `json:"scheme,omitempty" doc:"Verifier scheme, when the webhook resolved."`
	Reason    string `json:"reason" doc:"Rejection reason enum (perimeter_denied, read_only, rate_limited, operator_fault, verify_failed, bad_payload, dispatch_refused, …)."`
	Status    int    `json:"status,omitempty" doc:"HTTP status returned to the sender."`
	EventType string `json:"event_type,omitempty" doc:"Provider event type, when known at the rejection point."`
	DedupID   string `json:"dedup_id,omitempty" doc:"Provider delivery id, when known."`
	BodySize  int    `json:"body_size,omitempty" doc:"Raw request body size in bytes, when the body was read."`
}

// IsEventPayload marks WebhookRejectedPayload as an events.Payload variant.
func (WebhookRejectedPayload) IsEventPayload() {}

// ProjectIdentityStampedPayload carries one layer-write event for a scope
// identity reconcile. Source is one of generated, migrated_from_metadata,
// migrated_from_database, or cache_repair. Layer is one of L1, L2, or L3.
type ProjectIdentityStampedPayload struct {
	ScopeRoot string `json:"scope_root"`
	Source    string `json:"source"`
	Layer     string `json:"layer"`
	OldID     string `json:"old_id,omitempty"`
	NewID     string `json:"new_id"`
}

// IsEventPayload marks ProjectIdentityStampedPayload as an events.Payload variant.
func (ProjectIdentityStampedPayload) IsEventPayload() {}

// RequestFailedPayload is emitted on request.failed for any async
// operation that fails. The operation enum identifies which operation.
type RequestFailedPayload struct {
	RequestID    string          `json:"request_id" doc:"Correlation ID from the 202 response."`
	Operation    string          `json:"operation" enum:"city.create,city.unregister,session.create,session.message,session.submit,rig.create" doc:"Which operation failed."`
	ErrorCode    string          `json:"error_code" doc:"Machine-readable error code."`
	ErrorMessage string          `json:"error_message" doc:"Human-readable error description."`
	SessionID    string          `json:"session_id,omitempty" doc:"Session a failed session.create had already written, when the server could identify it, so the client can inspect or clean it up instead of retrying into a duplicate. Absence does not prove that no session was written. The event subject does not carry this ID; match the event to its request by request_id."`
	Op           *ConversationOp `json:"op,omitempty" doc:"The operation the failed request was recorded as, when it was."`
}

// IsEventPayload marks RequestFailedPayload as an events.Payload variant.
func (RequestFailedPayload) IsEventPayload() {}

// RequestAcceptedPayload is emitted on request.accepted when the API accepts an
// async session request and returns its 202. It marks the request as accepted
// for the outcome lookup; the outcome itself arrives as request.result.* or
// request.failed.
type RequestAcceptedPayload struct {
	RequestID string `json:"request_id" doc:"Correlation ID from the 202 response."`
	Operation string `json:"operation" enum:"session.create,session.message,session.submit" doc:"Which operation was accepted."`
}

// IsEventPayload marks RequestAcceptedPayload as an events.Payload variant.
func (RequestAcceptedPayload) IsEventPayload() {}

// SupervisorStartedPayload classifies how the previous supervisor
// instance exited, recorded once per supervisor startup. The cause is
// derived from the clean-shutdown handoff token the previous instance's
// STOPPING path leaves behind (and which every startup consumes), so
// flap alerts can distinguish a crash loop from deploy restarts.
type SupervisorStartedPayload struct {
	PreviousExit string `json:"previous_exit" enum:"clean,crash,unknown" doc:"How the previous supervisor instance exited: clean (it completed its STOPPING path and left the shutdown handoff token), crash (a prior instance ran but left no token), or unknown (no evidence of a prior instance)."`
}

// IsEventPayload marks SupervisorStartedPayload as an events.Payload variant.
func (SupervisorStartedPayload) IsEventPayload() {}

// SupervisorShutdownPayload attributes a supervisor shutdown trigger so
// operators can diagnose why the supervisor exited without scraping
// macOS unified log or launchd state. Recorded immediately before the
// supervisor cancels its context and begins the city-stop cascade.
type SupervisorShutdownPayload struct {
	Source     string `json:"source" enum:"signal,socket_stop" doc:"Which path triggered the shutdown."`
	Signal     string `json:"signal,omitempty" doc:"For source=signal, the human-readable signal name (e.g. \"terminated\", \"interrupt\"). Empty for socket_stop."`
	ClientAddr string `json:"client_addr,omitempty" doc:"For source=socket_stop, the address reported by the connecting client. Typically empty for unix-socket peers."`
	Mode       string `json:"mode" enum:"destructive,preserve_sessions,unknown" doc:"Resulting shutdown mode."`
}

// IsEventPayload marks SupervisorShutdownPayload as an events.Payload variant.
func (SupervisorShutdownPayload) IsEventPayload() {}

// SupervisorRequestPayload is a bounded audit record for the machine-wide
// supervisor API. It intentionally omits request bodies, query strings, raw
// remote addresses, and origins.
type SupervisorRequestPayload struct {
	Method          string `json:"method" doc:"HTTP method."`
	Path            string `json:"path" doc:"Request path with query string omitted and length bounded."`
	Status          int    `json:"status" doc:"HTTP response status code. Start-phase records use 0 before the final response status is known."`
	DurationMs      int64  `json:"duration_ms" doc:"Handler duration in milliseconds."`
	RemoteAddrClass string `json:"remote_addr_class" enum:"loopback,private,public,unknown" doc:"Network class of the remote address, not the raw address."`
	Host            string `json:"host,omitempty" doc:"Canonical Host header without port."`
	OriginAllowed   bool   `json:"origin_allowed" doc:"Whether the Origin header, if present, matched CORS policy."`
	Phase           string `json:"phase" enum:"start,complete" doc:"Audit phase. Long-lived event streams emit a start record immediately after Host validation, then a complete record when the handler returns. Non-stream requests emit complete only."`
	RequestID       string `json:"request_id,omitempty" doc:"The server-minted X-GC-Request-Id echoed to the client, so a client can correlate a failed request with this audit record and the api: log line."`
}

// IsEventPayload marks SupervisorRequestPayload as an events.Payload variant.
func (SupervisorRequestPayload) IsEventPayload() {}

// CityLifecyclePayload is the shape of non-terminal city.created and
// city.unregister_requested events recorded in the per-city event log
// during init/unregister for diagnostics.
type CityLifecyclePayload struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// IsEventPayload marks CityLifecyclePayload as an events.Payload variant.
func (CityLifecyclePayload) IsEventPayload() {}

// BeadEventPayload is the shape of every bead.* event payload
// (BeadCreated, BeadUpdated, BeadClosed, BeadDeleted). The payload carries a
// full snapshot of the bead as of the event; it is emitted by bd hooks and the
// beads CachingStore for local writes and reconcile-detected external changes.
// A bead.deleted may carry only the bead id, when its emitter held no snapshot
// of the deleted row.
type BeadEventPayload struct {
	Bead beads.Bead `json:"bead"`
}

// IsEventPayload marks BeadEventPayload as an events.Payload variant.
func (BeadEventPayload) IsEventPayload() {}

// UnmarshalJSON decodes a bead.* event payload via the shared canonical decoder
// (beads.DecodeBeadEventPayload): the raw bead snapshot CachingStore.notifyChange
// emits, with the wrapped {"bead": ...} form accepted as a tolerant fallback. A
// non-empty payload that does not decode to a bead with an id is an error, so a
// malformed payload surfaces at this typed boundary instead of decoding to a
// zero bead.
func (p *BeadEventPayload) UnmarshalJSON(data []byte) error {
	bead, ok := beads.DecodeBeadEventPayload(data)
	if !ok {
		return fmt.Errorf("decode bead event payload: not a bead snapshot with an id: %s", data)
	}
	p.Bead = bead
	return nil
}

// SessionLifecyclePayload is the typed payload for terminal session
// lifecycle events (session.stopped, session.crashed). Subscribers rely
// on SessionID to correlate the event with the session bead regardless
// of how the existing Subject envelope field is populated (sometimes a
// session ID, sometimes a template/display name — kept stable for
// backward compatibility). Template and Reason are diagnostic and may
// be empty when the emission site lacks the corresponding context.
type SessionLifecyclePayload struct {
	SessionID string `json:"session_id" doc:"Canonical session bead ID. Always present."`
	Template  string `json:"template,omitempty" doc:"Session template name when known at the emission site."`
	Reason    string `json:"reason,omitempty" doc:"Short human-readable reason."`
}

// IsEventPayload marks SessionLifecyclePayload as an events.Payload variant.
func (SessionLifecyclePayload) IsEventPayload() {}

// SessionLifecyclePayloadJSON builds the JSON wire form of a
// SessionLifecyclePayload for attachment to an events.Event.Payload
// field. Template and Reason are emitted only when non-empty.
func SessionLifecyclePayloadJSON(sessionID, template, reason string) json.RawMessage {
	b, _ := json.Marshal(SessionLifecyclePayload{
		SessionID: sessionID,
		Template:  template,
		Reason:    reason,
	})
	return b
}

// MoleculeResolvedPayload is the typed payload for molecule.resolved events.
// It records a molecule root's state transition at its auto-close site and
// joins it to the resolving session resolved from the root's stamped
// metadata. This is the attribution backbone the honesty-gate A/B program
// consumes to correlate a resolved molecule with the session, model, and
// cost that produced it. Session fields are empty when the root was closed
// before any reconcile stamped its identity (graceful degradation, not an
// error).
type MoleculeResolvedPayload struct {
	IssueID     string    `json:"issue_id" doc:"Molecule root bead ID that resolved."`
	FromStatus  string    `json:"from_status" doc:"Root status captured before the close mutated it."`
	ToStatus    string    `json:"to_status" doc:"Terminal status after resolution. Always \"closed\"."`
	Actor       string    `json:"actor" doc:"Identity that triggered the close (eventActor)."`
	SessionName string    `json:"session_name,omitempty" doc:"Resolving session name from gc.session_name. Empty if unstamped."`
	SessionID   string    `json:"session_id,omitempty" doc:"Resolving session ID from gc.session_id. Empty if unstamped."`
	WorkDir     string    `json:"work_dir,omitempty" doc:"Resolving session work dir from gc.work_dir. Empty if unstamped."`
	CloseReason string    `json:"close_reason,omitempty" doc:"close_reason stamped on the root."`
	Ts          time.Time `json:"ts" doc:"Resolution timestamp (UTC)."`
}

// IsEventPayload marks MoleculeResolvedPayload as an events.Payload variant.
func (MoleculeResolvedPayload) IsEventPayload() {}

// MoleculeResolvedPayloadJSON builds the JSON wire form of a
// MoleculeResolvedPayload for attachment to an events.Event.Payload field.
func MoleculeResolvedPayloadJSON(p MoleculeResolvedPayload) json.RawMessage {
	b, _ := json.Marshal(p)
	return b
}

// WorkerOperationEventPayload is the typed payload projected for
// worker.operation events on the supervisor event stream.
//
// Issue #1252 (1a) added the per-invocation cost/latency fields below
// (Model through CostUSDEstimate).
//
// # Consumer contract — read this before using the 1a fields
//
// Every 1a field is BEST-EFFORT and OPTIONAL. The wire encoding uses
// `omitempty` on each so an absent field literally does not appear in
// the JSON. Consumers MUST treat the absence of a field (or its
// zero value when reading typed Go) as "no data observed" and not as a
// real signal:
//
//   - PromptTokens=0 does NOT mean "this op was free"; it means token
//     extraction was not wired for this operation.
//   - CostUSDEstimate=0 does NOT mean "this op cost nothing"; it means
//     either tokens or pricing was not wired.
//   - Empty Model / PromptVersion / PromptSHA do NOT mean "no model" or
//     "version unknown"; they mean source-side wiring has not yet
//     propagated metadata into the event.
//
// Aggregations that sum across events (per-agent cost, per-rig token
// volumes) MUST filter to events that actually carry the field — for
// example by checking `Model != ""` before bucketing by model. New
// consumers should keep that presence check at their input boundary.
//
// # Wiring status (snapshot at PR #1272 merge)
//
// The "Wired" line on each field below tracks which source-side
// wiring has landed. As subsequent PRs land follow-up wiring, those
// lines should be updated. TestWorkerOperationPayload1aWiringStatusPin
// fails when the runtime drifts from these annotations, catching a
// missed update so consumer-side filtering can be revisited.
type WorkerOperationEventPayload struct {
	OpID        string    `json:"op_id"`
	Operation   string    `json:"operation"`
	Result      string    `json:"result"`
	SessionID   string    `json:"session_id,omitempty"`
	SessionName string    `json:"session_name,omitempty"`
	Provider    string    `json:"provider,omitempty"`
	Transport   string    `json:"transport,omitempty"`
	Template    string    `json:"template,omitempty"`
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at"`
	DurationMs  int64     `json:"duration_ms"`
	Queued      *bool     `json:"queued,omitempty"`
	Delivered   *bool     `json:"delivered,omitempty"`
	Error       string    `json:"error,omitempty"`

	// 1a fields. All omitempty; consumers must treat the field set as
	// best-effort. See the consumer contract on the type doc above.

	// Model is the LLM model identifier observed in this operation
	// (e.g. "claude-opus-4-8"). Sourced from session metadata.
	//
	// Wired: TODO — follow-up will tail sessionlog at finish() to
	// extract msg.Model.
	Model string `json:"model,omitempty" doc:"LLM model identifier (best-effort, may be absent until follow-up wiring lands)."`
	// AgentName is the agent identity that ran this operation
	// (e.g. "rig/polecat-1"). Distinct from SessionName which carries
	// the canonical session identity.
	//
	// Wired: YES — sourced from session.Info.AgentName, with
	// session.Info.Alias as a compatibility fallback.
	AgentName string `json:"agent_name,omitempty" doc:"Qualified agent identity (best-effort, absent if the session has no agent_name metadata or alias)."`
	// PromptVersion is the human-readable template version label from
	// frontmatter (`version:` field). Surfaced in dashboards for grouping.
	//
	// Wired: TODO — promptmeta.FrontMatter is computed (PR #1272) but
	// not propagated through session metadata into operation events
	// yet. Currently always absent on the wire.
	PromptVersion string `json:"prompt_version,omitempty" doc:"Template version frontmatter (best-effort, currently always absent; #1256 follow-up)."`
	// PromptSHA is the SHA-256 hex digest of the rendered prompt.
	// Distinguishes two runs that share PromptVersion but differ in
	// rendered bytes (unbumped template edit).
	//
	// Wired: TODO — promptmeta.SHA is computed (PR #1272) but not
	// propagated through session metadata yet. Currently always absent.
	PromptSHA string `json:"prompt_sha,omitempty" doc:"SHA-256 of the rendered prompt (best-effort, currently always absent; #1256 follow-up)."`
	// BeadID is the work bead this operation is acting on, when one
	// exists. Empty for operations not tied to a bead (e.g. lifecycle
	// transitions).
	//
	// Wired: TODO — operation context plumbing pending.
	BeadID string `json:"bead_id,omitempty" doc:"Work bead this operation is acting on (best-effort, may be absent for non-bead-scoped ops)."`
	// PromptTokens is the count of regular (non-cached) input tokens.
	// Treat absence as "not measured", not "zero".
	//
	// Wired: TODO — sessionlog/tail.go already extracts the value for
	// Claude; finish-time wiring through to this field is pending.
	PromptTokens int `json:"prompt_tokens,omitempty" doc:"Non-cached input tokens (best-effort, currently always absent; treat zero as 'not measured', not 'free')."`
	// CompletionTokens is the count of output tokens generated.
	// Treat absence as "not measured".
	//
	// Wired: TODO — see PromptTokens.
	CompletionTokens int `json:"completion_tokens,omitempty" doc:"Output tokens (best-effort, currently always absent)."`
	// CacheReadTokens is the count of cached input tokens read.
	// Distinct from PromptTokens because cache-read pricing is roughly
	// 10× cheaper than prompt pricing on Claude. Treat absence as
	// "not measured".
	//
	// Wired: TODO — see PromptTokens.
	CacheReadTokens int `json:"cache_read_tokens,omitempty" doc:"Cached input tokens read (best-effort, currently always absent)."`
	// CacheCreationTokens is the count of input tokens written into
	// the prompt cache during this invocation.
	//
	// Wired: TODO — see PromptTokens.
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty" doc:"Input tokens written into the prompt cache (best-effort, currently always absent)."`
	// LatencyMs is the wall-clock latency of the LLM invocation
	// itself, where measurable. Distinct from DurationMs which times
	// the wrapping operation.
	//
	// Wired: TODO — no LLM-invocation latency source exists yet.
	LatencyMs int64 `json:"latency_ms,omitempty" doc:"LLM invocation wall-clock latency (best-effort, currently always absent — no source)."`
	// CostUSDEstimate is a decision-support cost estimate computed
	// against the pricing seam (#1255, 1d). NOT invoice-grade. Treat
	// absence as "not measured", not "free".
	//
	// Wired: TODO — pricing.Registry exists (PR #1272); finish-time
	// wiring to compute cost from token counts is pending.
	CostUSDEstimate float64 `json:"cost_usd_estimate,omitempty" doc:"Estimated invocation cost in USD (best-effort, currently always absent; see #1255 for pricing seam)."`
	// RunID is the run-root identifier this operation belongs to, resolved
	// per-operation from the work/session bead metadata chain (workflow_id ||
	// molecule_id || gc.root_bead_id-or-self || bead id || session id for
	// manual chat). Wired: YES — resolved at finish() via beadmeta.ResolveRunID.
	RunID string `json:"run_id,omitempty" doc:"Run-root identifier for rolling this operation up to a workflow/molecule/chat run (best-effort)."`
	// Unpriced is a tri-state flag: absent = pricing not evaluated, true =
	// tokens observed but no price resolved (CostUSDEstimate not authoritative),
	// false = priced. Wired: TODO — set alongside CostUSDEstimate by the pricing
	// tier; currently always absent.
	Unpriced *bool `json:"unpriced,omitempty" doc:"True when tokens were observed but no price resolved (best-effort tri-state; absent = not evaluated)."`
}

// IsEventPayload marks WorkerOperationEventPayload as an events.Payload variant.
func (WorkerOperationEventPayload) IsEventPayload() {}

// SessionDrainAckedWithAssignedWorkPayload carries the bead-side context for
// a session that drain-acked while still holding the assignee on an open or
// in-progress work bead. The reconciler emits this as a mechanism-only
// signal (per gastownhall/gascity#2293) so pack-level subscribers can apply
// recovery policy without baking pack-specific knowledge into the SDK.
type SessionDrainAckedWithAssignedWorkPayload struct {
	SessionID  string `json:"session_id" doc:"Canonical session bead ID for the session that drain-acked."`
	BeadID     string `json:"bead_id" doc:"ID of the work bead still holding this session as its assignee."`
	Template   string `json:"template,omitempty" doc:"Pool template name when known at the emission site."`
	BeadStatus string `json:"bead_status,omitempty" doc:"Status of the stranded bead at emission time (typically 'in_progress' for cap-hit, 'open' if recovery races claim)."`
	Reason     string `json:"reason,omitempty" doc:"Short diagnostic context. Today both emission sites pass 'drain_acked_with_assigned_work'; reserved for finer-grained shape discriminators if later Shape-N variants land."`
}

// IsEventPayload marks SessionDrainAckedWithAssignedWorkPayload as an events.Payload variant.
func (SessionDrainAckedWithAssignedWorkPayload) IsEventPayload() {}

// SessionDrainAckedWithAssignedWorkPayloadJSON builds the JSON wire form for
// attachment to an events.Event.Payload field. Template, BeadStatus, and
// Reason are emitted only when non-empty.
func SessionDrainAckedWithAssignedWorkPayloadJSON(sessionID, beadID, template, beadStatus, reason string) json.RawMessage {
	b, _ := json.Marshal(SessionDrainAckedWithAssignedWorkPayload{
		SessionID:  sessionID,
		BeadID:     beadID,
		Template:   template,
		BeadStatus: beadStatus,
		Reason:     reason,
	})
	return b
}

// SessionStrandedPayload carries the machine-readable context for a
// session.stranded event: a pool session whose runtime exited while open or
// in-progress work beads still held it as assignee. The envelope Message
// renders the same facts as operator text (ID list truncated past ten);
// this payload is the untruncated machine contract so pack-level recovery
// subscribers can act on the stranded work without parsing message text.
type SessionStrandedPayload struct {
	SessionID   string   `json:"session_id" doc:"Canonical session bead ID for the stranded pool session (also the envelope Subject)."`
	SessionName string   `json:"session_name,omitempty" doc:"Runtime session name from the session bead metadata, when set."`
	Template    string   `json:"template,omitempty" doc:"Pool template name when known at the emission site."`
	WorkBeadIDs []string `json:"work_bead_ids,omitempty" doc:"IDs of the open/in-progress work beads still assigned to the session. Never truncated, unlike the envelope Message. Empty when the work-collection query failed at emission time."`
}

// IsEventPayload marks SessionStrandedPayload as an events.Payload variant.
func (SessionStrandedPayload) IsEventPayload() {}

// SessionStrandedPayloadJSON builds the JSON wire form for attachment to an
// events.Event.Payload field. SessionName, Template, and WorkBeadIDs are
// emitted only when non-empty.
func SessionStrandedPayloadJSON(sessionID, sessionName, template string, workBeadIDs []string) json.RawMessage {
	b, _ := json.Marshal(SessionStrandedPayload{
		SessionID:   sessionID,
		SessionName: sessionName,
		Template:    template,
		WorkBeadIDs: workBeadIDs,
	})
	return b
}

// SessionPoolSlotRetiredAtDrainDeadlinePayload carries the machine-readable
// context for a session.pool_slot_retired_at_drain_deadline event: a
// pool-managed seat that entered drain, never finalized its drain-ack, and was
// force-retired once the drain outlived the retire deadline.
//
// DrainAt and DrainAgeSeconds are the load-bearing fields. The bound retires
// the symptom, not the cause, so the age distribution across emissions is how
// operators tell "a handful of seats occasionally miss an ack" from "the
// drain-ack path is failing wholesale and this bound is absorbing it".
type SessionPoolSlotRetiredAtDrainDeadlinePayload struct {
	SessionID       string `json:"session_id" doc:"Canonical session bead ID for the retired pool seat."`
	SessionName     string `json:"session_name,omitempty" doc:"Runtime session name the seat held. This is the name the pool could not route around until the retirement freed it."`
	Template        string `json:"template,omitempty" doc:"Pool template name when known at the emission site."`
	DrainAt         string `json:"drain_at,omitempty" doc:"RFC3339 instant the seat entered drain (the drain_at metadata). Empty only if the marker was unreadable, in which case no retirement occurs."`
	DrainAgeSeconds int64  `json:"drain_age_seconds" doc:"Whole seconds the seat spent in drain before the deadline retired it. Always at least the retire deadline."`
}

// IsEventPayload marks SessionPoolSlotRetiredAtDrainDeadlinePayload as an
// events.Payload variant.
func (SessionPoolSlotRetiredAtDrainDeadlinePayload) IsEventPayload() {}

// SessionPoolSlotRetiredAtDrainDeadlinePayloadJSON builds the JSON wire form
// for attachment to an events.Event.Payload field. SessionName, Template, and
// DrainAt are emitted only when non-empty.
func SessionPoolSlotRetiredAtDrainDeadlinePayloadJSON(sessionID, sessionName, template, drainAt string, drainAge time.Duration) json.RawMessage {
	b, _ := json.Marshal(SessionPoolSlotRetiredAtDrainDeadlinePayload{
		SessionID:       sessionID,
		SessionName:     sessionName,
		Template:        template,
		DrainAt:         drainAt,
		DrainAgeSeconds: int64(drainAge / time.Second),
	})
	return b
}

// SessionStrandedClaimsPayload carries the machine-readable context for a
// session.stranded_claims event: claims no lane serves that stay assigned to
// a closed or retired session rather than being released into no lane.
type SessionStrandedClaimsPayload struct {
	SessionID   string          `json:"session_id" doc:"Canonical session bead ID of the closed or retired seat holding the claims."`
	SessionName string          `json:"session_name,omitempty" doc:"Runtime session name from the session bead metadata, when set."`
	Template    string          `json:"template,omitempty" doc:"Template of the seat, when set."`
	Kind        string          `json:"kind" doc:"What left the claims on the seat: its close reason (drained, orphaned, ...), killed, retired, or manual (gc session close)."`
	Claims      []StrandedClaim `json:"claims" doc:"The stranded claims, sorted by bead ID."`
}

// StrandedClaim is one claim a session.stranded_claims event reports.
type StrandedClaim struct {
	BeadID string `json:"bead_id" doc:"The claim's work bead ID."`
	Route  string `json:"route,omitempty" doc:"The route the claim would be released into, when it has one: no configured agent serves it."`
	Reason string `json:"reason" doc:"Why it was kept: unserved-route."`
}

// IsEventPayload marks SessionStrandedClaimsPayload as an events.Payload variant.
func (SessionStrandedClaimsPayload) IsEventPayload() {}

// SessionStrandedClaimsPayloadJSON builds the JSON wire form for attachment
// to an events.Event.Payload field.
func SessionStrandedClaimsPayloadJSON(sessionID, sessionName, template, kind string, claims []StrandedClaim) json.RawMessage {
	b, _ := json.Marshal(SessionStrandedClaimsPayload{
		SessionID:   sessionID,
		SessionName: sessionName,
		Template:    template,
		Kind:        kind,
		Claims:      claims,
	})
	return b
}

// BeadDeadAssigneeReopenedPayload is the typed payload for
// bead.dead_assignee_reopened events. Emitted when the reconciler reopens a
// routed work bead whose assignee no longer maps to any open session bead —
// the owning session closed/retired while the bead stayed assigned, so it sat
// open+routed but unclaimable. The reconciler clears DeadAssignee (empty-string
// clear) so the RoutedTo pool can reclaim BeadID; the payload makes the repair
// observable for eval/audit (mirrors BeadClaimRejectedPayload).
type BeadDeadAssigneeReopenedPayload struct {
	BeadID       string `json:"bead_id" doc:"ID of the reopened work bead (also the envelope Subject)."`
	DeadAssignee string `json:"dead_assignee,omitempty" doc:"The assignee identity that resolved to no open session bead, cleared by the reopen."`
	RoutedTo     string `json:"routed_to,omitempty" doc:"The gc.routed_to target the bead stays routed to after the reopen, when set."`
}

// IsEventPayload marks BeadDeadAssigneeReopenedPayload as an events.Payload variant.
func (BeadDeadAssigneeReopenedPayload) IsEventPayload() {}

// BeadDeadAssigneeReopenedPayloadJSON builds the JSON wire form for attachment
// to an events.Event.Payload field. DeadAssignee and RoutedTo are emitted only
// when non-empty.
func BeadDeadAssigneeReopenedPayloadJSON(beadID, deadAssignee, routedTo string) json.RawMessage {
	b, _ := json.Marshal(BeadDeadAssigneeReopenedPayload{
		BeadID:       beadID,
		DeadAssignee: deadAssignee,
		RoutedTo:     routedTo,
	})
	return b
}

// RoutedDemandStrandedPayload is the typed payload for routed_demand.stranded
// events. Emitted when one or more gc.routed_to demand beads (ready work
// beads, or order-dispatch pool-demand molecule/wisp beads) resolve to a
// template no session can ever wake for: the template resolves to no
// configured agent (dead/misspelled route), the agent is suspended, or the
// agent cannot support a generic ephemeral session — and no session is
// presently open for it. Severity mirrors the resolved
// demand.stranded_route_policy gate mode: "warning" under Auto (never blocks), "failure" under Require
// (also fails the owning order run). BeadIDs is the full, untruncated set of
// stranded demand beads routed to Template in this tick. Emission itself is
// throttled to first-sight plus one escalation (see FirstSeen/Escalated)
// rather than firing every reconcile tick for a persisting condition.
type RoutedDemandStrandedPayload struct {
	Severity  string   `json:"severity" doc:"Resolved policy severity for this detection: \"warning\" (Auto) or \"failure\" (Require)."`
	Template  string   `json:"template,omitempty" doc:"The gc.routed_to target that no session can currently wake for."`
	BeadIDs   []string `json:"bead_ids,omitempty" doc:"IDs of the stranded demand beads routed to Template. Never truncated."`
	FirstSeen string   `json:"first_seen,omitempty" doc:"RFC3339 timestamp the earliest bead driving this emission was first observed stranded; the escalation clock counts from here."`
	Escalated bool     `json:"escalated" doc:"False on the first-sight emission; true when re-emitted after a bead has sat stranded past the escalation threshold."`
}

// IsEventPayload marks RoutedDemandStrandedPayload as an events.Payload variant.
func (RoutedDemandStrandedPayload) IsEventPayload() {}

// RoutedDemandStrandedPayloadJSON builds the JSON wire form for attachment to
// an events.Event.Payload field. Template, BeadIDs, and FirstSeen are emitted
// only when non-empty/non-zero.
func RoutedDemandStrandedPayloadJSON(severity, template string, beadIDs []string, firstSeen time.Time, escalated bool) json.RawMessage {
	p := RoutedDemandStrandedPayload{
		Severity:  severity,
		Template:  template,
		BeadIDs:   beadIDs,
		Escalated: escalated,
	}
	if !firstSeen.IsZero() {
		p.FirstSeen = firstSeen.UTC().Format(time.RFC3339)
	}
	b, _ := json.Marshal(p)
	return b
}

// SessionUnknownStatePayload carries the machine-readable context for a
// session.unknown_state event: a session bead whose metadata state the
// reconciler does not recognize and therefore skips (forward-compatible
// rollback). The envelope Message renders the same facts as operator text;
// this payload is the machine contract so subscribers can correlate the stuck
// bead, compute how long it has been unrecognized, and distinguish the
// first-sight emission from the past-threshold escalation.
type SessionUnknownStatePayload struct {
	SessionID   string `json:"session_id" doc:"Canonical session bead ID for the unrecognized-state session (also the envelope Subject)."`
	SessionName string `json:"session_name,omitempty" doc:"Runtime session name from the session bead metadata, when set."`
	State       string `json:"state" doc:"The raw, unrecognized metadata state value the reconciler skipped."`
	FirstSeen   string `json:"first_seen,omitempty" doc:"RFC3339 timestamp the reconciler first observed this unrecognized state; the escalation clock counts from here."`
	Escalated   bool   `json:"escalated" doc:"False on the first-sight emission; true when re-emitted after the bead has sat unrecognized past the escalation threshold."`
}

// IsEventPayload marks SessionUnknownStatePayload as an events.Payload variant.
func (SessionUnknownStatePayload) IsEventPayload() {}

// SessionUnknownStatePayloadJSON builds the JSON wire form for attachment to an
// events.Event.Payload field. SessionName and FirstSeen are emitted only when
// set.
func SessionUnknownStatePayloadJSON(sessionID, sessionName, state string, firstSeen time.Time, escalated bool) json.RawMessage {
	p := SessionUnknownStatePayload{
		SessionID:   sessionID,
		SessionName: sessionName,
		State:       state,
		Escalated:   escalated,
	}
	if !firstSeen.IsZero() {
		p.FirstSeen = firstSeen.UTC().Format(time.RFC3339)
	}
	b, _ := json.Marshal(p)
	return b
}

// SessionConfigDriftDeferredPayload carries the machine-readable context for
// a session.config_drift_deferred event: a config-drift restart the reconciler
// defers because an ordinary seat holds assigned work. The envelope Message
// renders the same facts as operator text; this payload is the machine
// contract so subscribers can correlate the seat and the held bead, see which
// configuration fields drifted, and tell the first observation from the
// past-horizon escalation.
type SessionConfigDriftDeferredPayload struct {
	SessionID      string   `json:"session_id" doc:"Canonical session bead ID of the deferred seat (also the envelope Subject)."`
	SessionName    string   `json:"session_name,omitempty" doc:"Runtime session name from the session bead metadata, when set."`
	Template       string   `json:"template" doc:"Template of the seat."`
	DriftedFields  []string `json:"drifted_fields" nullable:"false" doc:"Names of the configuration fields whose fingerprint changed. Never null; empty when the stored fingerprint breakdown is unavailable."`
	WorkBeadID     string   `json:"work_bead_id" doc:"ID of the assigned work bead observed holding the restart back."`
	DeferredSince  string   `json:"deferred_since" doc:"RFC3339 timestamp the deferral episode was first recorded; the escalation clock counts from here."`
	PendingSeconds int64    `json:"pending_seconds" doc:"Whole seconds the episode had been deferred when the event fired."`
	Escalated      bool     `json:"escalated" doc:"False on the first observation; true on the single emission after the episode outlives [daemon] drift_deferral_escalate_after."`
}

// IsEventPayload marks SessionConfigDriftDeferredPayload as an events.Payload
// variant.
func (SessionConfigDriftDeferredPayload) IsEventPayload() {}

// SessionConfigDriftDeferredPayloadJSON builds the JSON wire form for
// attachment to an events.Event.Payload field. A nil driftedFields is sent as
// an empty list.
func SessionConfigDriftDeferredPayloadJSON(sessionID, sessionName, template string, driftedFields []string, workBeadID string, deferredSince time.Time, pending time.Duration, escalated bool) json.RawMessage {
	if driftedFields == nil {
		driftedFields = []string{}
	}
	b, _ := json.Marshal(SessionConfigDriftDeferredPayload{
		SessionID:      sessionID,
		SessionName:    sessionName,
		Template:       template,
		DriftedFields:  driftedFields,
		WorkBeadID:     workBeadID,
		DeferredSince:  deferredSince.UTC().Format(time.RFC3339),
		PendingSeconds: int64(pending / time.Second),
		Escalated:      escalated,
	})
	return b
}

// Reasons carried by SessionPendingClearedPayload.Reason.
const (
	// PendingClearedResolved: the session is still probed but no longer
	// reports an interaction — it was answered (POST .../respond or at the
	// terminal) or withdrawn by the session itself.
	PendingClearedResolved = pendingwatch.ReasonResolved
	// PendingClearedReplaced: the session now reports a different request_id.
	// A session.pending for the new interaction follows immediately.
	PendingClearedReplaced = pendingwatch.ReasonReplaced
	// PendingClearedSessionGone: the session left the probed set (closed,
	// asleep, suspended, or otherwise no longer active).
	PendingClearedSessionGone = pendingwatch.ReasonSessionGone
)

// SessionPendingPayload is the typed payload for session.pending: a session
// gained a pending interaction. It carries the full interaction, the same
// shape GET /v0/city/{cityName}/session/{id}/pending returns, so a client can
// show the prompt and answer it with POST .../session/{id}/respond (passing
// request_id) without another read.
type SessionPendingPayload struct {
	SessionID string            `json:"session_id" doc:"Session bead ID awaiting a decision."`
	Template  string            `json:"template,omitempty" doc:"Session template, when known."`
	Alias     string            `json:"alias,omitempty" doc:"Session alias, when set."`
	RequestID string            `json:"request_id" doc:"Pending interaction request ID. Pass it to POST .../session/{id}/respond."`
	Kind      string            `json:"kind" doc:"Interaction kind (e.g. approval)."`
	Prompt    string            `json:"prompt,omitempty" doc:"Human-readable prompt."`
	Options   []string          `json:"options,omitempty" doc:"Answer options as the session shows them."`
	Metadata  map[string]string `json:"metadata,omitempty" doc:"Provider metadata (e.g. tool_name, source)."`
}

// IsEventPayload marks SessionPendingPayload as an events.Payload variant.
func (SessionPendingPayload) IsEventPayload() {}

// SessionPendingClearedPayload is the typed payload for
// session.pending_cleared: the interaction a previous session.pending
// announced is gone. SessionID and RequestID match that session.pending.
type SessionPendingClearedPayload struct {
	SessionID string `json:"session_id" doc:"Session bead ID from the matching session.pending."`
	RequestID string `json:"request_id" doc:"Request ID from the matching session.pending."`
	Kind      string `json:"kind" doc:"Interaction kind from the matching session.pending."`
	Reason    string `json:"reason" enum:"resolved,replaced,session_gone" doc:"Why it cleared: resolved (answered or withdrawn), replaced (a different interaction is now pending; its session.pending follows), or session_gone (the session is no longer active)."`
}

// IsEventPayload marks SessionPendingClearedPayload as an events.Payload variant.
func (SessionPendingClearedPayload) IsEventPayload() {}

// SessionCreatedPayload is the typed payload for session.created: a session
// joined the city's set of open sessions (its session bead was created open,
// or a closed one reopened). It carries the identity fields GET
// /v0/city/{cityName}/sessions shows for the session, so a client can add it
// to its list before reading the session in full.
type SessionCreatedPayload struct {
	SessionID string `json:"session_id" doc:"Session bead ID."`
	Template  string `json:"template,omitempty" doc:"Session template, when known."`
	Title     string `json:"title,omitempty" doc:"Session title."`
	Alias     string `json:"alias,omitempty" doc:"Session alias, when set."`
	AgentName string `json:"agent_name,omitempty" doc:"The concrete agent identity the session runs as: the agent's qualified name or a pool slot such as rig/worker-1. Empty when the session records none."`
}

// IsEventPayload marks SessionCreatedPayload as an events.Payload variant.
func (SessionCreatedPayload) IsEventPayload() {}

// SessionCreatedPayloadFor builds the session.created payload from a session's
// persisted projection.
func SessionCreatedPayloadFor(info session.Info) SessionCreatedPayload {
	return SessionCreatedPayload{
		SessionID: info.ID,
		Template:  info.Template,
		Title:     info.Title,
		Alias:     info.Alias,
		AgentName: info.AgentName,
	}
}

// SessionClosedPayload is the typed payload for session.closed: a session
// left the city's set of open sessions (its session bead closed). It repeats
// the session.created identity fields and the close reason the session bead
// records.
type SessionClosedPayload struct {
	SessionID string `json:"session_id" doc:"Session bead ID."`
	Template  string `json:"template,omitempty" doc:"Session template, when known."`
	Title     string `json:"title,omitempty" doc:"Session title."`
	Alias     string `json:"alias,omitempty" doc:"Session alias, when set."`
	AgentName string `json:"agent_name,omitempty" doc:"The concrete agent identity the session ran as. Empty when the session records none."`
	Reason    string `json:"reason,omitempty" doc:"The close reason the session bead records (its close_reason), when it records one."`
}

// IsEventPayload marks SessionClosedPayload as an events.Payload variant.
func (SessionClosedPayload) IsEventPayload() {}

// SessionClosedPayloadFor builds the session.closed payload from a session's
// persisted projection and the close reason its bead records.
func SessionClosedPayloadFor(info session.Info, reason string) SessionClosedPayload {
	return SessionClosedPayload{
		SessionID: info.ID,
		Template:  info.Template,
		Title:     info.Title,
		Alias:     info.Alias,
		AgentName: info.AgentName,
		Reason:    reason,
	}
}

// SessionWakeRefusedPayload is the typed payload for session.wake_refused: a
// durable explicit wake request refused before the session reached a live
// runtime (held, quarantined, or asleep past its idle-sleep window).
type SessionWakeRefusedPayload struct {
	SessionID   string `json:"session_id" doc:"Session bead ID."`
	SessionName string `json:"session_name,omitempty" doc:"Session display name, if known."`
	Template    string `json:"template,omitempty" doc:"Resolved session template."`
	Reason      string `json:"reason" doc:"Refusal reason: held, quarantined, or idle-sleep."`
	WakeRequest string `json:"wake_request" doc:"The wake_request metadata value that triggered this check (explicit)."`
	Attempts    int    `json:"attempts" doc:"wake_attempts recorded after this refusal."`
}

// IsEventPayload marks SessionWakeRefusedPayload as an events.Payload variant.
func (SessionWakeRefusedPayload) IsEventPayload() {}

// SessionWakeRefusedPayloadJSON builds the session.wake_refused payload.
func SessionWakeRefusedPayloadJSON(sessionID, sessionName, template, reason, wakeRequest string, attempts int) json.RawMessage {
	b, _ := json.Marshal(SessionWakeRefusedPayload{
		SessionID:   sessionID,
		SessionName: sessionName,
		Template:    template,
		Reason:      reason,
		WakeRequest: wakeRequest,
		Attempts:    attempts,
	})
	return b
}

func init() {
	// mail.* — all seven types share one payload shape.
	events.RegisterPayload(events.MailSent, MailEventPayload{})
	events.RegisterPayload(events.MailRead, MailEventPayload{})
	events.RegisterPayload(events.MailArchived, MailEventPayload{})
	events.RegisterPayload(events.MailMarkedRead, MailEventPayload{})
	events.RegisterPayload(events.MailMarkedUnread, MailEventPayload{})
	events.RegisterPayload(events.MailReplied, MailEventPayload{})
	events.RegisterPayload(events.MailDeleted, MailEventPayload{})

	// bead.* — carry the bead snapshot.
	events.RegisterPayload(events.BeadCreated, BeadEventPayload{})
	events.RegisterPayload(events.BeadUpdated, BeadEventPayload{})
	events.RegisterPayload(events.BeadClosed, BeadEventPayload{})
	events.RegisterPayload(events.BeadDeleted, BeadEventPayload{})
	events.RegisterPayload(events.BeadDeadAssigneeReopened, BeadDeadAssigneeReopenedPayload{})

	// routed_demand.* — carries the resolved policy severity, the stranded
	// gc.routed_to template, and the full stranded bead-ID set.
	events.RegisterPayload(events.RoutedDemandStranded, RoutedDemandStrandedPayload{})

	// session.* / convoy.* / controller.* / city.* / order.* /
	// provider.* — these events carry no structured payload today;
	// their semantics are fully captured by the envelope's Actor,
	// Subject, and Message fields. NoPayload registers an empty typed
	// shape so the spec still emits a discriminated-union variant
	// for the event type and the registry-coverage test passes.
	events.RegisterPayload(events.SessionWoke, events.NoPayload{})
	events.RegisterPayload(events.SessionStopped, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionCrashed, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionDraining, events.NoPayload{})
	events.RegisterPayload(events.SessionUndrained, events.NoPayload{})
	events.RegisterPayload(events.SessionQuarantined, events.NoPayload{})
	events.RegisterPayload(events.SessionIdleKilled, events.NoPayload{})
	events.RegisterPayload(events.SessionMaxAgeKilled, events.NoPayload{})
	events.RegisterPayload(events.SessionSuspended, events.NoPayload{})
	events.RegisterPayload(events.SessionUpdated, events.NoPayload{})
	events.RegisterPayload(events.SessionDrainAckedWithAssignedWork, SessionDrainAckedWithAssignedWorkPayload{})
	events.RegisterPayload(events.SessionDrainStopEscalated, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionStranded, SessionStrandedPayload{})
	events.RegisterPayload(events.SessionPoolSlotRetiredAtDrainDeadline, SessionPoolSlotRetiredAtDrainDeadlinePayload{})
	events.RegisterPayload(events.SessionStrandedClaims, SessionStrandedClaimsPayload{})
	events.RegisterPayload(events.SessionUnknownState, SessionUnknownStatePayload{})
	events.RegisterPayload(events.SessionConfigDriftDeferred, SessionConfigDriftDeferredPayload{})
	events.RegisterPayload(events.SessionWakeRefused, SessionWakeRefusedPayload{})
	events.RegisterPayload(events.SessionResetStalled, events.SessionResetStalledPayload{})
	events.RegisterPayload(events.SessionWorkQueryFailed, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionDrainFenceUnavailable, SessionLifecyclePayload{})
	events.RegisterPayload(events.WorkStartedUnrecorded, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionColdStartTimeout, events.NoPayload{})
	events.RegisterPayload(events.SessionConversationReset, SessionLifecyclePayload{})
	events.RegisterPayload(events.SessionPending, SessionPendingPayload{})
	events.RegisterPayload(events.SessionPendingCleared, SessionPendingClearedPayload{})
	events.RegisterPayload(events.SessionCreated, SessionCreatedPayload{})
	events.RegisterPayload(events.SessionClosed, SessionClosedPayload{})
	events.RegisterPayload(events.ConvoyCreated, events.NoPayload{})
	events.RegisterPayload(events.ConvoyClosed, events.NoPayload{})
	events.RegisterPayload(events.ControllerStarted, events.NoPayload{})
	events.RegisterPayload(events.ControllerStopped, events.NoPayload{})
	events.RegisterPayload(events.SupervisorStarted, SupervisorStartedPayload{})
	events.RegisterPayload(events.SupervisorShutdownRequested, SupervisorShutdownPayload{})
	events.RegisterPayload(events.SupervisorRequest, SupervisorRequestPayload{})
	events.RegisterPayload(events.CitySuspended, events.NoPayload{})
	events.RegisterPayload(events.CityResumed, events.NoPayload{})
	// Typed async request result events.
	events.RegisterPayload(events.RequestResultCityCreate, CityCreateSucceededPayload{})
	events.RegisterPayload(events.RequestResultCityUnregister, CityUnregisterSucceededPayload{})
	events.RegisterPayload(events.RequestResultSessionCreate, SessionCreateSucceededPayload{})
	events.RegisterPayload(events.RequestResultSessionMessage, SessionMessageSucceededPayload{})
	events.RegisterPayload(events.RequestResultSessionSubmit, SessionSubmitSucceededPayload{})
	events.RegisterPayload(events.RequestResultRigCreate, RigCreateSucceededPayload{})
	events.RegisterPayload(events.RigProvisionProgress, RigProvisionProgressPayload{})
	events.RegisterPayload(events.RequestFailed, RequestFailedPayload{})
	events.RegisterPayload(events.RequestAccepted, RequestAcceptedPayload{})

	// Non-terminal city lifecycle events (diagnostics only).
	events.RegisterPayload(events.CityCreated, CityLifecyclePayload{})
	events.RegisterPayload(events.CityUnregisterRequested, CityLifecyclePayload{})

	events.RegisterPayload(events.OrderFired, events.NoPayload{})
	events.RegisterPayload(events.OrderCompleted, events.NoPayload{})
	events.RegisterPayload(events.OrderFailed, events.NoPayload{})

	// webhook.* — E8 supervisor webhook receiver observability.
	events.RegisterPayload(events.WebhookReceived, WebhookReceivedPayload{})
	events.RegisterPayload(events.WebhookRejected, WebhookRejectedPayload{})
	events.RegisterPayload(events.ProviderSwapped, events.NoPayload{})
	events.RegisterPayload(events.WorkerOperation, WorkerOperationEventPayload{})
	events.RegisterPayload(events.ProjectIdentityStamped, ProjectIdentityStampedPayload{})
	events.RegisterPayload(events.MoleculeResolved, MoleculeResolvedPayload{})

	// gc.store.maintenance.* — supervisor StoreMaintenanceLoop outcomes.
	events.RegisterPayload(events.StoreMaintenanceDone, events.StoreMaintenanceDonePayload{})
	events.RegisterPayload(events.StoreMaintenanceFailed, events.StoreMaintenanceFailedPayload{})

	// gc.store.disk_* — ENOSPC pre-flight events emitted before CALL DOLT_GC.
	events.RegisterPayload(events.StoreDiskWarn, events.StoreDiskWarnPayload{})
	events.RegisterPayload(events.StoreDiskCritical, events.StoreDiskCriticalPayload{})
}
