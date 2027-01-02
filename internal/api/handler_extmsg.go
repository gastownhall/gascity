package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/session"
)

// extmsgEmitEvent builds an event emitter closure for extmsg handlers.
// The payload parameter is the events.Payload sealed interface so only
// types registered in the central event-payload registry are accepted
// — ad-hoc map[string]any emissions are a compile-time error
// (Principle 7). The json.Marshal below is the internal bus
// serialization permitted by the Principle 4 edge case; the SSE
// projection decodes these bytes back into the typed Go variant via
// events.DecodePayload before emitting on the wire.
func (s *Server) extmsgEmitEvent() func(string, string, events.Payload) {
	ep := s.state.EventProvider()
	if ep == nil {
		return func(string, string, events.Payload) {}
	}
	return func(eventType, subject string, payload events.Payload) {
		b, err := json.Marshal(payload)
		if err != nil {
			fmt.Fprintf(os.Stderr, "extmsg: marshal event payload: %v\n", err)
			return
		}
		ep.Record(events.Event{
			Type:    eventType,
			Subject: subject,
			Payload: b,
		})
	}
}

// extmsgDefaultAgentForConversation builds the InboundDeps default-route
// resolver from [[extmsg.default_route]] config: it maps an unrouted
// inbound conversation to the qualified identity of the configured agent.
// A route naming an agent that does not resolve to a configured named
// session is logged and skipped — the message stays unrouted rather than
// failing the inbound on a config error.
func (s *Server) extmsgDefaultAgentForConversation() func(extmsg.ConversationRef) string {
	cfg := s.state.Config()
	if cfg == nil || len(cfg.ExtMsg.DefaultRoutes) == 0 {
		return nil
	}
	return func(ref extmsg.ConversationRef) string {
		agent := cfg.ExtMsgDefaultRouteAgent(ref.Provider, ref.AccountID)
		if agent == "" {
			return ""
		}
		spec, ok, err := s.findNamedSessionSpecForTarget(agent)
		if err != nil || !ok {
			log.Printf("extmsg: default-route agent %q for %s/%s does not resolve to a configured named session (err=%v)", agent, ref.Provider, ref.AccountID, err)
			return ""
		}
		return spec.Identity
	}
}

// extmsgResolveSessionSelector builds the OutboundDeps session-selector
// resolver: it maps a selector — a configured agent identity, session name,
// alias, or concrete session bead ID — to the concrete ID of a live session,
// without materializing one. HandleOutbound uses it to authorize publishes on
// agent-bound conversations.
func (s *Server) extmsgResolveSessionSelector() func(ctx context.Context, selector string) (string, error) {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return nil
	}
	return func(ctx context.Context, selector string) (string, error) {
		return s.resolveSessionTargetIDWithContext(ctx, store, selector, apiSessionResolveOptions{})
	}
}

func extmsgHandleLabel(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return value
	}
	if idx := strings.LastIndex(value, "/"); idx >= 0 && idx+1 < len(value) {
		return value[idx+1:]
	}
	return value
}

func (s *Server) extmsgSessionHandleForSelector(selector string) string {
	sessions := s.state.Stores().Sessions()
	if sessions == (beads.SessionStore{}) {
		return extmsgHandleLabel(selector)
	}
	resolvedID, err := session.ResolveSessionIDAllowClosed(sessions, selector)
	if err != nil {
		return extmsgHandleLabel(selector)
	}
	return s.extmsgSessionHandleForResolvedID(resolvedID, selector)
}

func (s *Server) extmsgSessionHandleForResolvedID(resolvedID, fallback string) string {
	store := s.state.Stores().Sessions()
	if store == (beads.SessionStore{}) {
		return extmsgHandleLabel(fallback)
	}
	source, ok := session.NewStore(store).ExtmsgHandleSource(resolvedID)
	if !ok || source == "" {
		return extmsgHandleLabel(fallback)
	}
	return extmsgHandleLabel(source)
}

// extmsgNotifyMembers sends a peer-publication reminder to transcript members
// via the session message API. This treats membership as the routing truth and
// lets session resolution materialize or wake named sessions on first receive.
//
// explicitTarget, when non-empty, carries the address-by-handle target so
// peer members can self-silence on off-target messages (see #2484). Outbound
// reply broadcasts and self-update notifications pass "" because they are
// not addressed to a specific agent.
func (s *Server) extmsgNotifyMembers(
	ctx context.Context,
	conv extmsg.ConversationRef,
	actorDisplayName string,
	actorKind string,
	text string,
	excludeSelector string,
	explicitTarget string,
	messageDetails ...extmsgNotifyReminder,
) {
	messageReminder := extmsgNotifyReminder{
		ActorDisplay: actorDisplayName, ActorKind: actorKind, Text: text, ExplicitTarget: explicitTarget,
	}
	if len(messageDetails) > 0 {
		messageReminder.ProviderMessageID = messageDetails[0].ProviderMessageID
		messageReminder.Attribution = messageDetails[0].Attribution
	}
	svc := s.state.ExtMsgServices()
	// Sessions class, and a WRITE path: the member fan-out below materializes a
	// configured named session that has no live bead yet, so through the work
	// store on a relocated city every cold-wake mints a stranded session bead.
	store := s.state.Stores().Sessions()
	if svc == nil || store == (beads.SessionStore{}) {
		return
	}
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "extmsg-notify"}
	explicitTargetSessionID := extmsgNotifyExplicitTargetSessionID(ctx, svc, conv, messageReminder.ExplicitTarget)
	members, err := svc.Transcript.ListMemberships(ctx, caller, conv)
	if err != nil {
		log.Printf("extmsg: ListMemberships failed for %s/%s: %v", conv.Provider, conv.ConversationID, err)
		return
	}
	if len(members) == 0 {
		// Membership is the routing truth for this fan-out: zero members means
		// the message notifies nobody. That is legitimate for a conversation
		// with no bound/participating sessions, but when it happens on a bound
		// conversation it is the hq-ar4 black hole — make it observable either
		// way instead of returning in silence.
		log.Printf("extmsg: no transcript members for %s/%s — nobody notified (actor=%q)", conv.Provider, conv.ConversationID, actorDisplayName)
		return
	}

	excludedResolvedID := ""
	excludedSelector := apiNormalizeSessionTarget(excludeSelector)
	if selector := strings.TrimSpace(excludeSelector); selector != "" {
		resolvedID, err := s.resolveSessionTargetIDWithContext(ctx, store, selector, apiSessionResolveOptions{})
		if err != nil {
			log.Printf("extmsg: resolve sender %s failed: %v", selector, err)
		} else {
			excludedResolvedID = resolvedID
		}
	}

	// One session can hold several memberships: ensureReplayMemberships grants
	// a room-bound seat its selector, its session name and its live bead, and
	// they all resolve to the same session. Notify each resolved session once,
	// whichever of its memberships resolves first.
	var notifiedMu sync.Mutex
	notified := make(map[string]struct{}, len(members))
	firstNotify := func(resolvedID string) bool {
		notifiedMu.Lock()
		defer notifiedMu.Unlock()
		if _, ok := notified[resolvedID]; ok {
			return false
		}
		notified[resolvedID] = struct{}{}
		return true
	}

	notifyResolved := func(sessionSelector, resolvedID string) {
		if !firstNotify(resolvedID) {
			return
		}
		handle := s.extmsgSessionHandleForResolvedID(resolvedID, sessionSelector)
		reminder := messageReminder
		reminder.Provider = conv.Provider
		reminder.ConversationID = conv.ConversationID
		reminder.RecipientSelector = sessionSelector
		reminder.RecipientSessionID = resolvedID
		reminder.Handle = handle
		reminder.ExplicitTargetSessionID = explicitTargetSessionID
		nudge := s.extmsgNotice(reminder)
		if err := s.sendBackgroundMessageToSession(ctx, store, resolvedID, nudge); err != nil {
			log.Printf("extmsg: notify %s failed: %v", sessionSelector, err)
		}
	}

	var wg sync.WaitGroup
	for _, m := range members {
		wg.Add(1)
		go func(sessionSelector string) {
			defer wg.Done()
			if excludedSelector != "" && apiNormalizeSessionTarget(sessionSelector) == excludedSelector {
				return
			}
			preexistingID, preErr := s.resolveSessionTargetIDWithContext(ctx, store, sessionSelector, apiSessionResolveOptions{})
			if preErr == nil && preexistingID != "" {
				if excludedResolvedID != "" && preexistingID == excludedResolvedID {
					return
				}
				notifyResolved(sessionSelector, preexistingID)
				return
			}
			resolvedID, err := s.resolveSessionIDMaterializingNamedWithContext(ctx, store, sessionSelector)
			if err != nil {
				log.Printf("extmsg: resolve session %s failed: %v", sessionSelector, err)
				return
			}
			if preErr != nil {
				log.Printf("extmsg: materialized session %s as %s for conversation %s/%s", sessionSelector, resolvedID, conv.Provider, conv.ConversationID)
			}
			if excludedResolvedID != "" && resolvedID == excludedResolvedID {
				return
			}
			notifyResolved(sessionSelector, resolvedID)
		}(m.SessionID)
	}
	wg.Wait()
}

func extmsgNotifyExplicitTargetSessionID(ctx context.Context, svc *extmsg.Services, conv extmsg.ConversationRef, explicitTarget string) string {
	if strings.TrimSpace(explicitTarget) == "" || svc == nil || svc.Groups == nil {
		return ""
	}
	route, err := svc.Groups.ResolveInbound(ctx, extmsg.ExternalInboundMessage{
		Conversation:   conv,
		ExplicitTarget: explicitTarget,
	})
	if err != nil {
		log.Printf("extmsg: resolve explicit target %q for %s/%s failed: %v", explicitTarget, conv.Provider, conv.ConversationID, err)
		return ""
	}
	if route == nil || route.Match != extmsg.GroupRouteExplicitTarget {
		return ""
	}
	return strings.TrimSpace(route.TargetSessionID)
}

func (s *Server) extmsgNotifyInboundMembers(ctx context.Context, msg extmsg.ExternalInboundMessage) {
	actorKind := "agent"
	if !msg.Actor.IsBot {
		actorKind = "human"
	}
	s.extmsgNotifyMembers(ctx, msg.Conversation, msg.Actor.DisplayName, actorKind, msg.Text, "", msg.ExplicitTarget, extmsgNotifyReminder{
		ProviderMessageID: msg.ProviderMessageID, Attribution: msg.Attribution,
	})
}

// titleCaseProvider uppercases the first ASCII byte of a provider name.
// Used to avoid a golang.org/x/text/cases dependency just for one
// capitalization in the inbound nudge — provider names are always
// short lowercase ASCII identifiers (slack, discord, ...).
func titleCaseProvider(name string) string {
	if name == "" {
		return ""
	}
	first := name[0]
	if first >= 'a' && first <= 'z' {
		return string(first-'a'+'A') + name[1:]
	}
	return name
}

// extmsgNotifyReminder collects the inputs the inbound-message
// <system-reminder> block is constructed from. Externally-supplied fields
// (ActorDisplay, Text, ExplicitTarget) are sanitized via
// extmsg.SanitizeForSystemReminder inside formatExtmsgNotifyReminder before
// interpolation; callers should not pre-sanitize.
//
// ExplicitTarget carries the provider-resolved address-by-handle target (set
// when an inbound was addressed to a specific agent via @handle: prefix or a
// subteam mention). When non-empty and not routed to the receiving session,
// formatExtmsgNotifyReminder emits a "do not reply" discriminator line so
// peer sessions can self-silence on off-target messages. See
// gastownhall/gascity#2484.
type extmsgNotifyReminder struct {
	Provider                string
	ConversationID          string
	ActorDisplay            string
	ActorKind               string
	Text                    string
	RecipientSelector       string
	RecipientSessionID      string
	Handle                  string
	ExplicitTarget          string
	ExplicitTargetSessionID string
	ProviderMessageID       string
	Attribution             map[string]string
	// AttributionOmitted replaces the attribution with a note that it was
	// left out, for a notice it would not fit.
	AttributionOmitted bool
}

// formatExtmsgNotifyReminder builds the inbound-message reminder body.
// Attacker-controllable fields (ActorDisplay, Text, ExplicitTarget) are
// stripped of literal <system-reminder> open/close sequences before being
// interpolated into the reminder block. Without this guard, an external
// sender can inject the sequence and break out of the legitimate reminder,
// injecting attacker-controlled instructions into the receiving agent's
// prompt. See gastownhall/gascity#2195.
//
// When ExplicitTarget is non-empty and does not target the receiving session,
// a discriminator line is appended so peer sessions can self-silence on
// messages addressed to a different agent. See gastownhall/gascity#2484.
func formatExtmsgNotifyReminder(r extmsgNotifyReminder) string {
	providerCLI := strings.ToLower(r.Provider)
	providerDisplay := titleCaseProvider(providerCLI)
	safeActor := extmsg.SanitizeForSystemReminder(r.ActorDisplay)
	safeText := extmsg.SanitizeForSystemReminder(r.Text)

	var b strings.Builder
	fmt.Fprintf(&b,
		"<system-reminder>\nNew message in shared conversation %s/%s:\n\n"+
			"- %s (%s): %s\n\n",
		r.Provider, r.ConversationID,
		safeActor, r.ActorKind, safeText,
	)
	if target := strings.TrimSpace(r.ExplicitTarget); target != "" && !extmsgNotifyReminderTargetsRecipient(r, target) {
		safeTarget := extmsg.SanitizeForSystemReminder(target)
		fmt.Fprintf(&b,
			"Addressed to: @%s — if that is not you, do not reply.\n\n",
			safeTarget,
		)
	}
	if len(r.Attribution) > 0 {
		writeExtmsgAttribution(&b, r)
	}
	fmt.Fprintf(&b,
		"To reply in %s, write your response to a file and run:\n"+
			"  gc %s reply-current --conversation-id %s --body-file <path>\n"+
			"Prefix your reply with your agent handle in bold (e.g., **%s:** your message).\n"+
			"</system-reminder>",
		providerDisplay,
		providerCLI, r.ConversationID,
		r.Handle,
	)
	return b.String()
}

// writeExtmsgAttribution writes the reminder's provider message ID and its
// attribution, or the note that the attribution was omitted.
func writeExtmsgAttribution(b *strings.Builder, r extmsgNotifyReminder) {
	messageID := extmsg.SanitizeForSystemReminder(r.ProviderMessageID)
	if r.AttributionOmitted {
		fmt.Fprintf(b, "Provider message ID: %q\n%s\n\n", messageID, extmsgAttributionOmittedNote)
		return
	}
	// JSON encoding preserves adapter-defined strings and escapes control
	// characters and HTML, including reminder delimiter sequences.
	attribution, err := json.Marshal(r.Attribution)
	if err != nil {
		// A string dictionary is always encodable. Preserve a diagnostic
		// if that contract ever changes rather than silently dropping it.
		log.Printf("extmsg: encode inbound attribution: %v", err)
		return
	}
	fmt.Fprintf(b, "Provider message ID: %q\nAdapter-asserted attribution (trusted only as far as the adapter): %s\n\n",
		messageID, attribution)
}

func extmsgNotifyReminderTargetsRecipient(r extmsgNotifyReminder, target string) bool {
	if targetSessionID := strings.TrimSpace(r.ExplicitTargetSessionID); targetSessionID != "" {
		return strings.TrimSpace(r.RecipientSessionID) == targetSessionID ||
			apiNormalizeSessionTarget(r.RecipientSelector) == apiNormalizeSessionTarget(targetSessionID)
	}
	return strings.EqualFold(target, strings.TrimSpace(r.Handle))
}
