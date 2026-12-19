package extmsg

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// PublishRoute names how HandleOutbound authorizes a publish to a target.
type PublishRoute string

const (
	// PublishRouteBinding means the conversation is bound to the session:
	// 1:1, or to an agent that resolves to it.
	PublishRouteBinding PublishRoute = "binding"
	// PublishRouteGroup means the session is a participant of the group rooted
	// at the conversation, and the conversation has no binding.
	PublishRouteGroup PublishRoute = "group"
)

// PublishTarget is a conversation a session may publish to, with the route
// HandleOutbound authorizes that publish through. BindingID is set on the
// binding route; GroupID, ParticipantID and Handle on the group route.
// SessionID is a 1:1 binding's owner selector, the live session an agent
// binding's agent resolves to, or the participant's session.
type PublishTarget struct {
	Conversation  ConversationRef
	Route         PublishRoute
	BindingID     string
	GroupID       string
	ParticipantID string
	Handle        string
	SessionID     string
}

// ListPublishTargets returns every conversation the session named by
// sessionSelector may publish to, one target per conversation, sorted by
// conversation. resolve is the session selector resolver HandleOutbound
// authorizes publishes with (OutboundDeps.ResolveSessionSelector): a target is
// listed only when HandleOutbound, given the same resolver, accepts a publish
// to it from sessionSelector.
//
// It reads the bindings and participants stored under any address of the
// selector's live session (its bead ID, session name or alias), so a session
// finds the rooms it joined under a seat before it materialized:
//   - a 1:1 session binding the session owns (ownsSessionBinding);
//   - an agent binding whose agent resolves, through resolve, to the
//     selector's live session. An agent binding stores the agent's configured
//     identity, which the agent's named session carries as its alias;
//   - a room the session participates in whose root conversation has no
//     binding. HandleOutbound authorizes a bound conversation by its binding
//     alone, so a bound room is listed only by its binding, as above.
//
// A binding stored under any other selector is not found, even when
// HandleOutbound accepts a publish through it. Without resolve, no agent
// binding is listed, and a 1:1 binding only for its exact owner selector, as
// HandleOutbound decides without one.
func (s *bindingService) ListPublishTargets(ctx context.Context, sessionSelector string, resolve SessionSelectorResolver) ([]PublishTarget, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	sessionSelector = strings.TrimSpace(sessionSelector)
	if sessionSelector == "" {
		return nil, fmt.Errorf("%w: session_id required", ErrInvalidInput)
	}
	identity, err := resolveSessionIdentity(s.sessions, sessionSelector)
	if err != nil {
		return nil, err
	}
	publisher := &targetPublisher{identity: identity, resolve: resolve, liveSessions: make(map[string]string)}
	targets := make(map[string]PublishTarget)
	if err := s.collectBindingTargets(ctx, publisher, targets); err != nil {
		return nil, err
	}
	if err := s.collectGroupTargets(ctx, publisher, targets); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(targets))
	for key := range targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]PublishTarget, 0, len(keys))
	for _, key := range keys {
		out = append(out, targets[key])
	}
	return out, nil
}

// collectBindingTargets adds a binding target for every conversation whose
// active binding the session owns, among the bindings stored under one of its
// addresses: 1:1 bindings by their owner's session ID or name, agent bindings
// by their agent.
func (s *bindingService) collectBindingTargets(ctx context.Context, publisher *targetPublisher, targets map[string]PublishTarget) error {
	items, err := s.listByLabels(publisher.identity, bindingSessionLabel, bindingSessionNameLabel, bindingAgentLabel)
	if err != nil {
		return fmt.Errorf("list bindings by session: %w", err)
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return err
		}
		if !hasLabel(item, "gc:extmsg-binding") {
			continue
		}
		record, err := decodeBindingBead(item)
		if err != nil {
			return err
		}
		key := conversationLockKey(record.Conversation)
		if seen[key] {
			continue
		}
		seen[key] = true
		active, err := s.ResolveByConversation(ctx, record.Conversation)
		if err != nil {
			return err
		}
		if err := publisher.addBindingTarget(ctx, active, targets); err != nil {
			return err
		}
	}
	return nil
}

// collectGroupTargets adds a target for every open group the session
// participates in under any of its addresses (addGroupTarget).
func (s *bindingService) collectGroupTargets(ctx context.Context, publisher *targetPublisher, targets map[string]PublishTarget) error {
	items, err := s.listByLabels(publisher.identity, groupParticipantSessionLabel, groupParticipantSessionNameLabel)
	if err != nil {
		return fmt.Errorf("list group participants by session: %w", err)
	}
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return err
		}
		if !hasLabel(item, "gc:extmsg-participant") || item.Status == "closed" {
			continue
		}
		participant, err := decodeParticipantBead(item)
		if err != nil {
			return err
		}
		if err := s.addGroupTarget(ctx, publisher, participant, targets); err != nil {
			return err
		}
	}
	return nil
}

// addGroupTarget adds the open group participant belongs to when the
// participant is held under one of the session's addresses: a group target
// when the group's root conversation has no binding, and its binding target
// when the session owns that binding (a room bound to anyone else is
// omitted). A root conversation that already has a target keeps it unless
// preferParticipant prefers this participant.
func (s *bindingService) addGroupTarget(ctx context.Context, publisher *targetPublisher, participant ConversationGroupParticipant, targets map[string]PublishTarget) error {
	if err := overlayLiveParticipantSessionID(s.sessions, &participant); err != nil {
		return newSafeOperationError("resolve publish target participant live session", err)
	}
	if !publisher.identity.matches(participant.SessionID) {
		return nil
	}
	group, ok, err := s.openGroup(participant.GroupID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	key := conversationLockKey(group.RootConversation)
	if existing, ok := targets[key]; ok && !preferParticipant(existing, participant, publisher.identity) {
		return nil
	}
	binding, err := s.ResolveByConversation(ctx, group.RootConversation)
	if err != nil {
		return err
	}
	if binding != nil {
		return publisher.addBindingTarget(ctx, binding, targets)
	}
	targets[key] = PublishTarget{
		Conversation:  group.RootConversation,
		Route:         PublishRouteGroup,
		GroupID:       group.ID,
		ParticipantID: participant.ID,
		Handle:        participant.Handle,
		SessionID:     participant.SessionID,
	}
	return nil
}

// listByLabels lists the beads labeled, under each label function, with any
// of the identity's addresses, each bead once, in first-seen order.
func (s *bindingService) listByLabels(identity sessionIdentity, labels ...func(string) string) ([]beads.Bead, error) {
	seen := make(map[string]bool)
	var out []beads.Bead
	for _, key := range identity.keys {
		for _, label := range labels {
			items, err := s.store.List(beads.ListQuery{Label: label(key)})
			if err != nil {
				return nil, err
			}
			for _, item := range items {
				if !seen[item.ID] {
					seen[item.ID] = true
					out = append(out, item)
				}
			}
		}
	}
	return out, nil
}

// openGroup returns the group with groupID when it is an open group bead.
func (s *bindingService) openGroup(groupID string) (ConversationGroupRecord, bool, error) {
	if strings.TrimSpace(groupID) == "" {
		return ConversationGroupRecord{}, false, nil
	}
	item, err := s.store.Get(groupID)
	if err != nil {
		return ConversationGroupRecord{}, false, fmt.Errorf("get group %s: %w", groupID, err)
	}
	if !hasLabel(item, "gc:extmsg-group") || item.Status == "closed" {
		return ConversationGroupRecord{}, false, nil
	}
	group, err := decodeGroupBead(item)
	if err != nil {
		return ConversationGroupRecord{}, false, err
	}
	return group, true, nil
}

// preferParticipant reports whether participant should replace the group
// target already recorded for its root: only a participant held under the
// exact selector replaces one held under another address, mirroring
// ResolveOutbound's exact-first match.
func preferParticipant(existing PublishTarget, participant ConversationGroupParticipant, identity sessionIdentity) bool {
	if existing.Route != PublishRouteGroup || existing.GroupID != participant.GroupID {
		return false
	}
	selector := identity.keys[0]
	return existing.SessionID != selector && participant.SessionID == selector
}

// targetPublisher decides, for the session ListPublishTargets lists for,
// whether HandleOutbound accepts a publish from it through a binding.
type targetPublisher struct {
	// identity holds the session's addresses; keys[0] is the selector it
	// presented.
	identity sessionIdentity
	resolve  SessionSelectorResolver
	// liveSessions memoizes resolve per selector: the live session it names,
	// or "" when it names none or several.
	liveSessions map[string]string
}

// addBindingTarget adds binding's conversation as a binding target when the
// session owns binding (bindingSession).
func (p *targetPublisher) addBindingTarget(ctx context.Context, binding *SessionBindingRecord, targets map[string]PublishTarget) error {
	if binding == nil {
		return nil
	}
	sessionID, owned, err := p.bindingSession(ctx, *binding)
	if err != nil || !owned {
		return err
	}
	targets[conversationLockKey(binding.Conversation)] = PublishTarget{
		Conversation: binding.Conversation,
		Route:        PublishRouteBinding,
		BindingID:    binding.ID,
		SessionID:    sessionID,
	}
	return nil
}

// bindingSession reports whether the session owns binding as HandleOutbound
// decides, and the session a publish through it is credited to: a 1:1
// binding's owner selector when the session owns it (ownsSessionBinding), or
// the live session an agent binding's agent resolves to when that is the
// session's own (agentSession).
func (p *targetPublisher) bindingSession(ctx context.Context, binding SessionBindingRecord) (string, bool, error) {
	if binding.AgentName != "" {
		return p.agentSession(ctx, binding.AgentName)
	}
	owned, err := ownsSessionBinding(ctx, p.resolve, p.identity.keys[0], binding)
	return binding.SessionID, owned, err
}

// agentSession resolves agent and the session's selector through the
// resolver and reports whether they name the same live session, the rule
// HandleOutbound authorizes an agent-bound publish by, returning the agent's
// live session. Without a resolver, or when the agent or the selector names
// no live session or names several, HandleOutbound refuses the publish and
// the session owns no agent binding.
func (p *targetPublisher) agentSession(ctx context.Context, agent string) (string, bool, error) {
	if p.resolve == nil {
		return "", false, nil
	}
	callerID, err := p.liveSession(ctx, p.identity.keys[0])
	if err != nil || callerID == "" {
		return "", false, err
	}
	agentID, err := p.liveSession(ctx, agent)
	if err != nil {
		return "", false, err
	}
	return agentID, agentID == callerID, nil
}

// liveSession resolves selector, once per listing, to the live session it
// names, or "" when it names none or several. Any other resolver failure is
// returned as a safe operation error that carries no selector.
func (p *targetPublisher) liveSession(ctx context.Context, selector string) (string, error) {
	if id, ok := p.liveSessions[selector]; ok {
		return id, nil
	}
	id, err := p.resolve(ctx, selector)
	switch {
	case errors.Is(err, session.ErrSessionNotFound), errors.Is(err, session.ErrAmbiguous):
		id = ""
	case err != nil:
		return "", newSafeOperationError("resolve publish target session", err)
	}
	p.liveSessions[selector] = id
	return id, nil
}
