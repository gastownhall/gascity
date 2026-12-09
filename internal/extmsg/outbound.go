package extmsg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// MetadataKeySourceSessionID was the reserved metadata key used to
// propagate the originating gc session id across the publish wire before
// PublishRequest gained a native SessionID field (gc-kvt). It is no
// longer written by gc; it is retained here only because some adapter
// binaries still fall back to it when PublishRequest.SessionID is empty
// (e.g. an old gc binary publishing through a newer adapter). New code
// must populate PublishRequest.SessionID directly.
const MetadataKeySourceSessionID = "source_session_id"

// OutboundRequest specifies what to publish to an external conversation.
type OutboundRequest struct {
	SessionID        string
	Conversation     ConversationRef
	Text             string
	ReplyToMessageID string
	IdempotencyKey   string
	Metadata         map[string]string
}

// OutboundResult captures the outcome of a publish operation.
type OutboundResult struct {
	Receipt         PublishReceipt
	DeliveryContext *DeliveryContextRecord        `json:"DeliveryContext,omitempty"`
	TranscriptEntry *ConversationTranscriptRecord `json:"TranscriptEntry,omitempty"`
}

// SessionSelectorResolver resolves a session selector — a configured agent
// identity, session name, alias, or concrete session bead ID — to the
// concrete ID of a live session, without materializing one. The API layer
// supplies its session target resolution, which needs the city config to
// resolve configured agent identities.
type SessionSelectorResolver func(ctx context.Context, selector string) (string, error)

// OutboundDeps bundles the dependencies for outbound processing.
//
// ResolveSessionSelector is required only to publish on agent-bound
// conversations. Without it, a 1:1 binding accepts only its exact owner
// selector.
type OutboundDeps struct {
	Services               Services
	Registry               *AdapterRegistry
	EmitEvent              func(eventType, subject string, payload events.Payload)
	ResolveSessionSelector SessionSelectorResolver
}

// outboundRoute is how HandleOutbound authorized a publish: the session the
// publish is credited to (delivery context owner and event subject) and, on a
// binding path, the binding generation.
type outboundRoute struct {
	publishingSession string
	bindingGeneration int64
}

// HandleOutbound publishes a message from a session to an external conversation.
//
// Pipeline:
//  1. Resolve active binding for the conversation.
//  2. If a binding exists, verify the caller session owns it. If no binding
//     exists but the caller passed a SessionID, fall back to group routing:
//     the publish is authorized when the SessionID is a participant of the
//     group bound to the conversation (mirrors the inbound group fallback).
//  3. Look up adapter by conversation ref.
//  4. Call adapter.Publish.
//  5. Record delivery context.
//  6. Append outbound entry to transcript.
//  7. Emit event for the caller to fan out peer notifications.
//
// On the group-fallback path the publishing session is req.SessionID and
// BindingGeneration is zero — the group authorization model has no
// monotonic generation concept. Downstream consumers in the producer path
// do not compare generations against zero today.
func HandleOutbound(ctx context.Context, deps OutboundDeps, caller Caller, req OutboundRequest) (*OutboundResult, error) {
	if deps.Registry == nil {
		return nil, errors.New("adapter registry is nil")
	}

	// Step 1: Resolve binding.
	binding, err := deps.Services.Bindings.ResolveByConversation(ctx, req.Conversation)
	if err != nil {
		return nil, fmt.Errorf("resolving binding: %w", err)
	}

	// Step 2: Authorize the publish.
	route, err := authorizeOutbound(ctx, deps, binding, req)
	if err != nil {
		return nil, err
	}

	// Step 3: Look up adapter.
	adapter := deps.Registry.LookupByConversation(req.Conversation)
	if adapter == nil {
		return nil, fmt.Errorf("no adapter for %s/%s", req.Conversation.Provider, req.Conversation.AccountID)
	}

	// Step 4: Publish. SessionID is propagated to the adapter as a
	// first-class field on PublishRequest (gc-kvt); adapters that need
	// per-session behavior (e.g. Slack identity overrides) read it
	// directly. The caller-supplied metadata flows through unchanged.
	//
	// Field-by-field assignment is intentional even though the structs
	// currently share a shape — OutboundRequest is the API caller's input
	// surface and PublishRequest is the gc-to-adapter wire contract; any
	// future divergence (e.g. an internal-only OutboundRequest field)
	// must not silently leak onto the wire.
	receipt, err := adapter.Publish(ctx, PublishRequest{ //nolint:staticcheck // S1016: field-by-field copy is intentional, not a struct conversion — see comment above
		SessionID:        req.SessionID,
		Conversation:     req.Conversation,
		Text:             req.Text,
		ReplyToMessageID: req.ReplyToMessageID,
		IdempotencyKey:   req.IdempotencyKey,
		Metadata:         req.Metadata,
	})
	if err != nil {
		return nil, fmt.Errorf("adapter publish: %w", err)
	}

	result := &OutboundResult{Receipt: *receipt}

	// If the publish was not delivered, return the receipt without recording.
	if !receipt.Delivered {
		return result, nil
	}

	// Step 5: Record delivery context (session-binding path only).
	//
	// Delivery context tracks per-binding publish state and requires a
	// non-zero BindingGeneration tied to an active binding — neither
	// applies on the group fallback path. Recording is intentionally
	// skipped there; transcript append below still runs and remains the
	// authoritative outbound record for group flows. The agent-binding
	// path is skipped for the same reason: the delivery service
	// revalidates ownership against the binding's session ID, which an
	// agent binding does not pin, so the transcript is the authoritative
	// outbound record there too.
	now := time.Now()
	if binding != nil && binding.AgentName == "" {
		dc := DeliveryContextRecord{
			SessionID:         route.publishingSession,
			Conversation:      req.Conversation,
			BindingGeneration: route.bindingGeneration,
			LastPublishedAt:   now,
			LastMessageID:     receipt.MessageID,
			SourceSessionID:   req.SessionID,
			Metadata:          req.Metadata,
		}
		if err := deps.Services.Delivery.Record(ctx, caller, dc); err != nil {
			// Delivery context recording is important but not fatal.
			// The message was already published.
			result.DeliveryContext = nil
		} else {
			result.DeliveryContext = &dc
		}
	}

	// Step 6: Append outbound transcript entry.
	entry, err := deps.Services.Transcript.Append(ctx, AppendTranscriptInput{
		Caller:            caller,
		Conversation:      req.Conversation,
		Kind:              TranscriptMessageOutbound,
		Provenance:        TranscriptProvenanceLive,
		ProviderMessageID: receipt.MessageID,
		Text:              req.Text,
		SourceSessionID:   req.SessionID,
		CreatedAt:         now,
		Metadata:          req.Metadata,
	})
	// Transcript append is non-fatal (whether hydration-pending or otherwise);
	// the message was already published. If it failed, the entry was not written.
	if err == nil {
		result.TranscriptEntry = &entry
	}

	// Step 7: Emit event.
	// Wake and peer fanout are handled by the caller. The event subject is
	// the publishing session. On the 1:1 binding path it is the binding's
	// stored owner selector, which differs from req.SessionID when Step 2
	// admitted the owner presenting another address of the same live
	// session. On the agent-binding path it is the session the agent
	// resolves to, and on the group fallback path the caller's session.
	if deps.EmitEvent != nil {
		deps.EmitEvent(events.ExtMsgOutbound, route.publishingSession, OutboundEventPayload{
			Provider:       req.Conversation.Provider,
			ConversationID: req.Conversation.ConversationID,
			Session:        req.SessionID,
			MessageID:      receipt.MessageID,
		})
	}

	return result, nil
}

// authorizeOutbound is HandleOutbound's Step 2: it authorizes a publish to
// req.Conversation, whose active binding is binding (nil when unbound).
func authorizeOutbound(ctx context.Context, deps OutboundDeps, binding *SessionBindingRecord, req OutboundRequest) (outboundRoute, error) {
	switch {
	case binding != nil && binding.AgentName != "":
		return authorizeAgentBinding(ctx, deps.ResolveSessionSelector, *binding, req)
	case binding != nil:
		return authorizeSessionBinding(ctx, deps, *binding, req)
	case req.SessionID == "":
		// No binding and no caller session — preserve the historical error
		// string so external callers that pattern-match it stay green.
		return outboundRoute{}, fmt.Errorf("no active binding for conversation %s/%s",
			req.Conversation.Provider, req.Conversation.ConversationID)
	default:
		return authorizeGroupRoute(ctx, deps.Services.Groups, req)
	}
}

// authorizeAgentBinding authorizes a publish on an agent-bound conversation.
// Agent-bound conversations defer session identity to delivery time: the
// publish is authorized when the caller's session is the one the bound agent
// currently resolves to, and is credited to that session.
func authorizeAgentBinding(ctx context.Context, resolve SessionSelectorResolver, binding SessionBindingRecord, req OutboundRequest) (outboundRoute, error) {
	if resolve == nil {
		return outboundRoute{}, fmt.Errorf("conversation %s/%s is bound to agent %s but no session selector resolution is available",
			req.Conversation.Provider, req.Conversation.ConversationID, binding.AgentName)
	}
	agentSessionID, err := resolve(ctx, binding.AgentName)
	if err != nil {
		return outboundRoute{}, fmt.Errorf("resolving bound agent %q session: %w", binding.AgentName, err)
	}
	if req.SessionID != "" {
		callerSessionID, err := resolve(ctx, req.SessionID)
		if err != nil {
			return outboundRoute{}, fmt.Errorf("resolving publishing session %q: %w", req.SessionID, err)
		}
		if callerSessionID != agentSessionID {
			return outboundRoute{}, fmt.Errorf("session %q does not own binding for conversation %s/%s (bound to agent %s, currently session %s)",
				req.SessionID, req.Conversation.Provider, req.Conversation.ConversationID, binding.AgentName, agentSessionID)
		}
	}
	return outboundRoute{publishingSession: agentSessionID, bindingGeneration: binding.BindingGeneration}, nil
}

// authorizeSessionBinding authorizes a publish on a conversation bound 1:1 to
// a session when the caller owns the binding (ownsSessionBinding), and
// credits it to the binding's session.
func authorizeSessionBinding(ctx context.Context, deps OutboundDeps, binding SessionBindingRecord, req OutboundRequest) (outboundRoute, error) {
	owned, err := ownsSessionBinding(ctx, deps.ResolveSessionSelector, req.SessionID, binding)
	if err != nil {
		return outboundRoute{}, err
	}
	if !owned {
		// Cross-wire: the caller is trying to post into a channel owned by
		// another session. Surface it as a structured warning before
		// rejecting, so the otherwise-silent misroute is observable (RCA
		// gc-5aie6). The error contract below is unchanged.
		if deps.EmitEvent != nil {
			deps.EmitEvent(events.ExtMsgOutboundChannelMismatch, req.SessionID, OutboundChannelMismatchPayload{
				Provider:       req.Conversation.Provider,
				ConversationID: req.Conversation.ConversationID,
				PostingSession: req.SessionID,
				OwnerSession:   binding.SessionID,
			})
		}
		return outboundRoute{}, fmt.Errorf("session %q does not own binding for conversation %s/%s (bound to %s)",
			req.SessionID, req.Conversation.Provider, req.Conversation.ConversationID, binding.SessionID)
	}
	return outboundRoute{publishingSession: binding.SessionID, bindingGeneration: binding.BindingGeneration}, nil
}

// authorizeGroupRoute authorizes a publish on an unbound conversation when
// the caller is a participant of the group bound to it, and credits it to the
// caller's session.
func authorizeGroupRoute(ctx context.Context, groups GroupService, req OutboundRequest) (outboundRoute, error) {
	decision, err := groups.ResolveOutbound(ctx, req.Conversation, req.SessionID)
	if err != nil {
		return outboundRoute{}, fmt.Errorf("resolving group route: %w", err)
	}
	if decision == nil || decision.Match != GroupRouteParticipantMatch {
		return outboundRoute{}, fmt.Errorf("no active binding for conversation %s/%s",
			req.Conversation.Provider, req.Conversation.ConversationID)
	}
	return outboundRoute{publishingSession: req.SessionID}, nil
}

// ownsSessionBinding reports whether the session presenting caller owns the
// 1:1 session binding: it presents the binding's stored owner selector, or
// another address of the same live session (sameLiveSession), since a binding
// stored under a seat, session name or alias is still that session's. An
// empty caller asserts no session and is not checked. HandleOutbound
// authorizes a publish through a session binding by this rule, and
// ListPublishTargets lists a session binding by it.
func ownsSessionBinding(ctx context.Context, resolve SessionSelectorResolver, caller string, binding SessionBindingRecord) (bool, error) {
	if caller == "" || binding.SessionID == caller {
		return true, nil
	}
	return sameLiveSession(ctx, resolve, caller, binding.SessionID)
}

// sameLiveSession reports whether two different selectors name the same live
// session, so a 1:1 binding stored under one address of a session (a seat,
// session name or alias) is owned by the same session presenting another (its
// live bead ID). A nil resolver, or a selector that names no session, is not
// the same session. Any other resolver failure is returned as a safe
// operation error that carries neither selector.
func sameLiveSession(ctx context.Context, resolve SessionSelectorResolver, caller, owner string) (bool, error) {
	if resolve == nil {
		return false, nil
	}
	callerID, err := resolve(ctx, caller)
	switch {
	case errors.Is(err, session.ErrSessionNotFound):
		return false, nil
	case err != nil:
		return false, newSafeOperationError("resolve publishing session", err)
	}
	ownerID, err := resolve(ctx, owner)
	switch {
	case errors.Is(err, session.ErrSessionNotFound):
		return false, nil
	case err != nil:
		return false, newSafeOperationError("resolve binding owner session", err)
	}
	return callerID != "" && callerID == ownerID, nil
}
